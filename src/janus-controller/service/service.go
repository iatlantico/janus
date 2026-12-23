package service

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Instituto-Atlantico/go-acapy-client"
	"github.com/Instituto-Atlantico/janus/pkg/agents"
	"github.com/Instituto-Atlantico/janus/pkg/controller_handlers"
	"github.com/Instituto-Atlantico/janus/pkg/helper"
	"github.com/Instituto-Atlantico/janus/pkg/mqtt_pub"
	"github.com/Instituto-Atlantico/janus/pkg/sensors"

	log "github.com/Instituto-Atlantico/janus/pkg/logger"
	_ "github.com/Instituto-Atlantico/janus/src/janus-controller/service/docs"
	httpSwagger "github.com/swaggo/http-swagger"
)

type Device struct {
	Client            *acapy.Client
	ConnectionID      string
	BrokerCredentials mqtt_pub.BrokerCredentials
}

type Service struct {
	ServerClient     *acapy.Client
	Agents           map[string]*Device
	CredDefinitionId string

	// agentsMu guards Agents, which is read by the collector and written by the API handlers concurrently
	agentsMu sync.RWMutex
}

const defaultSchemaId = "EZpfyRHcXuohyTvbgsrg7S:2:janus-sensors:1.0"

var AllowedPermissions = []string{
	"temperature", "humidity",
}

func (s *Service) setAgent(ip string, device *Device) {
	s.agentsMu.Lock()
	defer s.agentsMu.Unlock()
	s.Agents[ip] = device
}

func (s *Service) getAgent(ip string) (*Device, bool) {
	s.agentsMu.RLock()
	defer s.agentsMu.RUnlock()
	device, ok := s.Agents[ip]
	return device, ok
}

func (s *Service) removeAgent(ip string) {
	s.agentsMu.Lock()
	defer s.agentsMu.Unlock()
	delete(s.Agents, ip)
}

// snapshotAgents returns a copy of the agents map, safe to iterate without holding the lock
func (s *Service) snapshotAgents() map[string]*Device {
	s.agentsMu.RLock()
	defer s.agentsMu.RUnlock()
	snapshot := make(map[string]*Device, len(s.Agents))
	for ip, device := range s.Agents {
		snapshot[ip] = device
	}
	return snapshot
}

func (s *Service) agentIPs() []string {
	s.agentsMu.RLock()
	defer s.agentsMu.RUnlock()
	ips := make([]string, 0, len(s.Agents))
	for ip := range s.Agents {
		ips = append(ips, ip)
	}
	sort.Strings(ips)
	return ips
}

// @title janus-issuer
// @version 1.0
func (s *Service) Init(serverAgentIp string) {
	var err error

	s.ServerClient = acapy.NewClient(fmt.Sprintf("http://%s:8002", serverAgentIp))
	_, err = helper.TryUntilNoError(s.ServerClient.Status, 20)
	if err != nil {
		log.FatalLogger("Timeout when trying to connect with issuer aca-py agent")
	}

	// the ledger may be reset, so the default schema is not guaranteed to exist
	schemaId, err := agents.GetOrCreateSchema(s.ServerClient, defaultSchemaId, "janus-sensors", "1.0", AllowedPermissions)
	if err != nil {
		log.FatalLogger(err)
	}
	log.InfoLogger("Using schema %s", schemaId)

	// create cred definition
	log.InfoLogger("Looking for a valid credential definition")

	s.CredDefinitionId, err = agents.GetCredDef(s.ServerClient, schemaId)

	if err != nil {
		if err.Error() == "empty" {
			log.InfoLogger("No previously created credential definition found. Issuing a new one")

			s.CredDefinitionId, err = agents.CreateCredDef(s.ServerClient, schemaId)
			if err != nil {
				log.FatalLogger(err)
			}
		} else {
			log.FatalLogger(err)
		}
	}

	log.InfoLogger("Credential definition created with ID: %s", s.CredDefinitionId)

	s.Agents = make(map[string]*Device)
}

func (s *Service) RunCollector(timeoutInSeconds int) {
	ticker := time.NewTicker(time.Duration(timeoutInSeconds) * time.Second)

	go func() {
		for range ticker.C {
			for agentIP, agentClient := range s.snapshotAgents() {
				go s.collectAgent(agentIP, agentClient)
			}
		}
	}()
}

func (s *Service) collectAgent(agentIP string, agentClient *Device) {
	log.InfoLogger("Agent %s: Collecting sensor data", agentIP)
	sensorData, err := sensors.CollectSensorData(agentIP, "5000")
	if err != nil {
		log.ErrorLogger("Agent %s: Error collecting sensor data: %s", agentIP, err)
		return
	}

	validatedData := make(map[string]any)
	var validatedMu sync.Mutex // validatedData is written by one goroutine per sensor
	var wg sync.WaitGroup
	for name, value := range sensorData {
		wg.Add(1)
		go func(name string, value any) {
			defer wg.Done() // remove from wait group

			log.InfoLogger("Agent %s: Device %s sensor has value %v", agentIP, name, value)

			// request presentation proof for name
			presentationRequest, err := agents.CreateRequestPresentationForSensor(s.ServerClient, s.CredDefinitionId, agentClient.ConnectionID, name)
			if err != nil {
				log.ErrorLogger("Agent %s: Error creating presentation request for sensor %s: %s", agentIP, name, err)
				return
			}

			time.Sleep(2 * time.Second)

			credential, err := agents.GetCredential(agentClient.Client, "cred_def_id", s.CredDefinitionId)
			if err != nil {
				log.ErrorLogger("Agent %s: Error getting device credential: %s", agentIP, err)
				return
			}

			err = agents.SendPresentationByID(agentClient.Client, presentationRequest, credential)
			if err != nil {
				log.ErrorLogger("Agent %s: Error sending presentation for sensor %s: %s", agentIP, name, err)
				return
			}

			// wait for presentation to be ready
			_, err = helper.TryUntilNoError(func() ([]acapy.PresentationExchangeRecord, error) {
				return agents.IsPresentationDone(s.ServerClient, presentationRequest.ThreadID)
			}, 20)
			if err != nil {
				log.ErrorLogger("Agent %s: Timeout waiting for presentation done", agentIP)
				return
			}

			// if presentation is valid store value
			log.InfoLogger("Agent %s: Validating device sensors permissions for sensor %s", agentIP, name)
			result, err := agents.VerifyPresentationByID(s.ServerClient, presentationRequest)
			if err != nil {
				log.ErrorLogger("Agent %s: Error verifying presentation proof for sensor %s: %s", agentIP, name, err)
				return
			}
			if result.Verified == "true" {
				validatedMu.Lock()
				validatedData[name] = value
				validatedMu.Unlock()
			}
		}(name, value)
	}

	wg.Wait()

	log.InfoLogger("Agent %s: Allowed sensor data %v", agentIP, validatedData)

	if len(validatedData) == 0 {
		log.InfoLogger("Agent %s: No allowed sensor data to publish", agentIP)
		return
	}

	// send sensor data to Dojot upon presentation proof
	log.InfoLogger("Agent %s: Publishing message to Dojot", agentIP)
	err = mqtt_pub.PublishMessage(agentClient.BrokerCredentials, validatedData)
	if err != nil {
		log.ErrorLogger("Agent %s: Error publishing message to mqtt Broker: %s", agentIP, err)
	} else {
		log.InfoLogger("Agent %s: Message sent to Dojot", agentIP)
	}
}

// CreateProvision godoc
// @Summary Create a new provision
// @Description Create a new provision with the input payload
// @Tags provision
// @Accept  json
// @Produce  json
// @Param provision body controller_handlers.ProvisionBody true "Create provision"
// @Success 200 {object} controller_handlers.ProvisionBody
// @Router /provision [post]
func createProvision(s *Service) {
	http.HandleFunc("/provision", func(w http.ResponseWriter, r *http.Request) {
		//check method
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			fmt.Fprintf(w, "Invalid method")
			return
		}

		// parse body
		var provisionBody controller_handlers.ProvisionBody
		err := json.NewDecoder(r.Body).Decode(&provisionBody)

		if err != nil || !controller_handlers.ProvisionBodyIsValid(provisionBody) {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, "Invalid body")

			return
		}

		ip, err := helper.SSHHost(provisionBody.DeviceHostName)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, "Invalid body: deviceHostName must be on user@ip format")

			return
		}

		//create device object
		device := Device{}

		device.Client = acapy.NewClient(fmt.Sprintf("http://%s:8002", ip))

		device.BrokerCredentials = mqtt_pub.BrokerCredentials{
			Ip:       provisionBody.BrokerIp,
			Username: provisionBody.BrokerUsername,
			Password: provisionBody.BrokerPassword,
		}

		_, err = device.Client.Status()
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			log.ErrorLogger("Agent %s: Device agent is not running properly", ip)
			return
		}

		// Parse Permissions to credential previews
		permissionList := make([]acapy.CredentialPreviewAttributeV2, 0)

		for _, sensorType := range AllowedPermissions {

			allowed := helper.SliceContains(provisionBody.Permissions, sensorType)

			permission := acapy.CredentialPreviewAttributeV2{
				MimeType: "text/plain",
				Name:     sensorType,
				Value:    strconv.FormatBool(allowed),
			}

			permissionList = append(permissionList, permission)
		}

		log.InfoLogger("Agent %s: Device permission list %s", ip, permissionList)

		b, _ := json.Marshal(provisionBody)
		fmt.Fprint(w, string(b))

		go func() {
			log.InfoLogger("Agent %s: Exchanging invitation...", ip)
			invitationID, _, err := agents.ChangeInvitations(s.ServerClient, device.Client)
			if err != nil {
				log.ErrorLogger("Agent %s: %s", ip, err)
				return
			}
			device.ConnectionID = invitationID

			log.InfoLogger("Agent %s: Invitation accepted with ID %s", ip, invitationID)

			time.Sleep(5 * time.Second)

			log.InfoLogger("Agent %s: Looking for a valid credential", ip)
			cred, err := agents.GetCredential(device.Client, "cred_def_id", s.CredDefinitionId) //issue new credential only if no previous created
			if err != nil && err.Error() == "empty" {
				log.InfoLogger("Agent %s: No previously created credential found. Issuing a new credential", ip)

				err = agents.IssueCredential(s.ServerClient, s.CredDefinitionId, device.ConnectionID, permissionList)
				if err != nil {
					log.ErrorLogger("Agent %s: Error issuing credential: %s", ip, err)
					return
				}
				cred, err = helper.TryUntilNoError(func() (acapy.Credential, error) {
					return agents.GetCredential(device.Client, "cred_def_id", s.CredDefinitionId)
				}, 20)
				if err != nil {
					log.ErrorLogger("Agent %s: Timeout getting a credential", ip)
					return
				}
			} else if err != nil {
				log.ErrorLogger("Agent %s: Error looking for a credential: %s", ip, err)
				return
			}

			log.InfoLogger("Agent %s: Device credential %s ", ip, cred)

			s.setAgent(ip, &device)
		}()
	})
}

// GetAgents godoc
// @Summary Get details of all agents
// @Description Get a list with of all agents
// @Tags agents
// @Accept  json
// @Produce  json
// @Success 200
// @Router /agents [get]
func getAgents(s *Service) {
	http.HandleFunc("/agents", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, s.agentIPs())
	})
}

// DeleteAgent godoc
// @Summary Delete the agent identified by the given IP address
// @Description Delete the agent corresponding to the input IP address
// @Tags agents
// @Accept  json
// @Produce  json
// @Param IpAddress path string true "IP address of the device to be deleted"
// @Success 204 "No Content"
// @Router /agents/{IpAddress} [delete]
func deleteAgent(s *Service) {
	http.HandleFunc("/agents/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			w.WriteHeader(http.StatusMethodNotAllowed)
			fmt.Fprintf(w, "Invalid method")
			return
		}

		ip := strings.TrimPrefix(r.URL.Path, "/agents/")
		if ip == "" {
			w.WriteHeader(http.StatusUnprocessableEntity)
			fmt.Fprintf(w, "No agent ip was passed")
			return
		}

		device, ok := s.getAgent(ip)
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprintf(w, "Agent %s not found", ip)
			return
		}

		cred, err := agents.GetCredential(device.Client, "cred_def_id", s.CredDefinitionId)
		if err != nil && err.Error() == "empty" {
			log.InfoLogger("No credential found to delete")
		} else if err != nil {
			log.ErrorLogger("Error looking for credentials for agent %s: %s", ip, err)
		} else {
			log.InfoLogger("Deleting credential %s for agent %s", s.CredDefinitionId, ip)
			err = agents.DeleteCredential(device.Client, cred.Referent)
			if err != nil {
				log.ErrorLogger("Error Deleting credential of agent %s: %s", ip, err)
			}
		}

		s.removeAgent(ip)
		log.InfoLogger(" The Device with ip %s was removed", ip)
		w.WriteHeader(http.StatusNoContent)
	})
}

func (s *Service) RunApi(port string) {
	createProvision(s)
	getAgents(s)
	deleteAgent(s)

	http.HandleFunc("/swagger/", httpSwagger.WrapHandler)

	log.InfoLogger("Server listening on port %s", port)
	log.InfoLogger("Use endpoints by swagger on http://localhost:%s/swagger", port)
	err := http.ListenAndServe(fmt.Sprintf(":%s", port), nil)
	if err != nil {
		log.ErrorLogger("Server listening: %s", err)
	}
}
