package service

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Instituto-Atlantico/go-acapy-client"
	"github.com/stretchr/testify/assert"
)

// The handlers register themselves on http.DefaultServeMux, which allows a single
// registration per path, so every test shares one service and resets its agents.
var (
	testService  = &Service{CredDefinitionId: "def-1"}
	registerOnce sync.Once
)

func setupService(t *testing.T) *Service {
	t.Helper()
	registerOnce.Do(func() {
		createProvision(testService)
		getAgents(testService)
		deleteAgent(testService)
	})
	testService.agentsMu.Lock()
	testService.Agents = make(map[string]*Device)
	testService.agentsMu.Unlock()
	return testService
}

func serve(method, target, body string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	http.DefaultServeMux.ServeHTTP(recorder, request)
	return recorder
}

// fakeDeviceAgent plays a device ACA-Py admin API holding the given credentials
// and reports the credential ids it was asked to delete.
func fakeDeviceAgent(t *testing.T, credentialsJSON string) (*acapy.Client, *[]string) {
	t.Helper()
	var mu sync.Mutex
	deleted := []string{}
	mux := http.NewServeMux()
	mux.HandleFunc("/credentials", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"results":%s}`, credentialsJSON)
	})
	mux.HandleFunc("/credential/", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodDelete, r.Method)
		mu.Lock()
		deleted = append(deleted, strings.TrimPrefix(r.URL.Path, "/credential/"))
		mu.Unlock()
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return acapy.NewClient(server.URL), &deleted
}

func TestDeleteAgent(t *testing.T) {

	t.Run("should answer 404 instead of panicking for an unknown agent", func(t *testing.T) {
		setupService(t)

		var response *httptest.ResponseRecorder
		assert.NotPanics(t, func() {
			response = serve(http.MethodDelete, "/agents/10.0.0.9", "")
		})
		assert.Equal(t, http.StatusNotFound, response.Code)
	})

	t.Run("should answer 405 and keep the agent for methods other than DELETE", func(t *testing.T) {
		s := setupService(t)
		s.setAgent("10.0.0.1", &Device{})

		response := serve(http.MethodGet, "/agents/10.0.0.1", "")

		assert.Equal(t, http.StatusMethodNotAllowed, response.Code)
		_, stillThere := s.getAgent("10.0.0.1")
		assert.True(t, stillThere)
	})

	t.Run("should answer 422 when no ip is passed", func(t *testing.T) {
		setupService(t)

		response := serve(http.MethodDelete, "/agents/", "")

		assert.Equal(t, http.StatusUnprocessableEntity, response.Code)
	})

	t.Run("should delete the device credential and remove the agent", func(t *testing.T) {
		s := setupService(t)
		client, deleted := fakeDeviceAgent(t, `[{"referent":"cred-1"}]`)
		s.setAgent("10.0.0.1", &Device{Client: client})

		response := serve(http.MethodDelete, "/agents/10.0.0.1", "")

		assert.Equal(t, http.StatusNoContent, response.Code)
		assert.Equal(t, []string{"cred-1"}, *deleted)
		_, stillThere := s.getAgent("10.0.0.1")
		assert.False(t, stillThere)
	})

	t.Run("should remove the agent when it has no credential", func(t *testing.T) {
		s := setupService(t)
		client, deleted := fakeDeviceAgent(t, `[]`)
		s.setAgent("10.0.0.1", &Device{Client: client})

		response := serve(http.MethodDelete, "/agents/10.0.0.1", "")

		assert.Equal(t, http.StatusNoContent, response.Code)
		assert.Empty(t, *deleted)
		_, stillThere := s.getAgent("10.0.0.1")
		assert.False(t, stillThere)
	})
}

func TestCreateProvision(t *testing.T) {
	validBody := func(hostName string) string {
		return fmt.Sprintf(`{"deviceHostName":%q,"permissions":["temperature"],"brokerIp":"10.0.0.2","brokerUsername":"admin:a1","brokerPassword":"admin"}`, hostName)
	}

	t.Run("should answer 405 for methods other than POST", func(t *testing.T) {
		setupService(t)

		response := serve(http.MethodGet, "/provision", "")

		assert.Equal(t, http.StatusMethodNotAllowed, response.Code)
	})

	t.Run("should answer 400 for a body that is not json", func(t *testing.T) {
		setupService(t)

		response := serve(http.MethodPost, "/provision", "not json")

		assert.Equal(t, http.StatusBadRequest, response.Code)
	})

	for _, hostName := range []string{"rasp10.0.0.5", "@10.0.0.5", "rasp@"} {
		t.Run("should answer 400 instead of panicking for hostname "+hostName, func(t *testing.T) {
			s := setupService(t)

			var response *httptest.ResponseRecorder
			assert.NotPanics(t, func() {
				response = serve(http.MethodPost, "/provision", validBody(hostName))
			})
			assert.Equal(t, http.StatusBadRequest, response.Code)
			assert.Empty(t, s.agentIPs())
		})
	}
}

func TestGetAgents(t *testing.T) {
	s := setupService(t)
	s.setAgent("10.0.0.2", &Device{})
	s.setAgent("10.0.0.1", &Device{})

	response := serve(http.MethodGet, "/agents", "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.Equal(t, "[10.0.0.1 10.0.0.2]", response.Body.String())
}

// Run with -race: before the mutex, the collector and the handlers touched the
// agents map at the same time and the runtime aborted with concurrent map writes.
func TestAgentsConcurrentAccess(t *testing.T) {
	s := setupService(t)
	client, _ := fakeDeviceAgent(t, `[]`)

	var wg sync.WaitGroup
	var deletes atomic.Int32
	for i := 0; i < 20; i++ {
		ip := fmt.Sprintf("10.0.1.%d", i)
		wg.Add(4)
		go func() {
			defer wg.Done()
			s.setAgent(ip, &Device{Client: client})
		}()
		go func() {
			defer wg.Done()
			for range s.snapshotAgents() {
			}
		}()
		go func() {
			defer wg.Done()
			serve(http.MethodGet, "/agents", "")
		}()
		go func() {
			defer wg.Done()
			if serve(http.MethodDelete, "/agents/"+ip, "").Code == http.StatusNoContent {
				deletes.Add(1)
			}
		}()
	}
	wg.Wait()

	assert.Equal(t, 20-int(deletes.Load()), len(s.agentIPs()))
}
