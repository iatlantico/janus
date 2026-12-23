package controller_handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func validBody() ProvisionBody {
	return ProvisionBody{
		DeviceHostName: "rasp@192.168.0.5",
		Permissions:    []string{"temperature"},
		BrokerIp:       "192.168.0.2",
		BrokerUsername: "admin:a1998e",
		BrokerPassword: "admin",
	}
}

func TestProvisionBodyIsValid(t *testing.T) {

	t.Run("should pass if every field is filled", func(t *testing.T) {
		assert.True(t, ProvisionBodyIsValid(validBody()))
	})

	t.Run("should not pass if permissions are empty", func(t *testing.T) {
		body := validBody()
		body.Permissions = nil

		assert.False(t, ProvisionBodyIsValid(body))
	})

	t.Run("should not pass if hostname is empty", func(t *testing.T) {
		body := validBody()
		body.DeviceHostName = ""

		assert.False(t, ProvisionBodyIsValid(body))
	})
}

func TestRequestProvision(t *testing.T) {

	t.Run("should post the body to /provision and succeed on 200", func(t *testing.T) {
		var received ProvisionBody
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, http.MethodPost, r.Method)
			assert.Equal(t, "/provision", r.URL.Path)
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&received))
		}))
		defer server.Close()

		service := ControllerService{Address: strings.TrimPrefix(server.URL, "http://")}
		err := service.RequestProvision(validBody())

		assert.NoError(t, err)
		assert.Equal(t, validBody(), received)
	})

	t.Run("should return an error with the status instead of panicking on non 200", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer server.Close()

		service := ControllerService{Address: strings.TrimPrefix(server.URL, "http://")}

		var err error
		assert.NotPanics(t, func() {
			err = service.RequestProvision(validBody())
		})
		assert.ErrorContains(t, err, "500")
	})

	t.Run("should return an error if the controller is unreachable", func(t *testing.T) {
		server := httptest.NewServer(http.NotFoundHandler())
		address := strings.TrimPrefix(server.URL, "http://")
		server.Close()

		err := ControllerService{Address: address}.RequestProvision(validBody())

		assert.Error(t, err)
	})
}
