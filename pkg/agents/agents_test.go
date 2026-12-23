package agents

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Instituto-Atlantico/go-acapy-client"
	"github.com/stretchr/testify/assert"
)

// fakeAgent starts an httptest server that plays the ACA-Py admin API with the given routes
func fakeAgent(t *testing.T, routes map[string]http.HandlerFunc) *acapy.Client {
	t.Helper()
	mux := http.NewServeMux()
	for pattern, handler := range routes {
		mux.HandleFunc(pattern, handler)
	}
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return acapy.NewClient(server.URL)
}

// offlineAgent returns a client pointing to an address where nothing is listening.
// The ACA-Py client reports HTTP error statuses as success, so a refused connection
// is the way to make it return an error.
func offlineAgent() *acapy.Client {
	server := httptest.NewServer(http.NotFoundHandler())
	url := server.URL
	server.Close()
	return acapy.NewClient(url)
}

func respond(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(body))
	}
}

func TestGetCredential(t *testing.T) {

	t.Run("should return the first credential found", func(t *testing.T) {
		client := fakeAgent(t, map[string]http.HandlerFunc{
			"/credentials": respond(`{"results":[{"referent":"cred-1"}]}`),
		})

		cred, err := GetCredential(client, "cred_def_id", "def-1")

		assert.NoError(t, err)
		assert.Equal(t, "cred-1", cred.Referent)
	})

	t.Run("should return the empty error when there is no credential", func(t *testing.T) {
		client := fakeAgent(t, map[string]http.HandlerFunc{
			"/credentials": respond(`{"results":[]}`),
		})

		_, err := GetCredential(client, "cred_def_id", "def-1")

		assert.EqualError(t, err, "empty")
	})

	t.Run("should return an error instead of exiting when the agent is unreachable", func(t *testing.T) {
		_, err := GetCredential(offlineAgent(), "cred_def_id", "def-1")

		assert.Error(t, err)
		assert.NotEqual(t, "empty", err.Error())
	})
}

func TestSendPresentationByID(t *testing.T) {
	request := acapy.PresentationExchangeRecord{ThreadID: "thread-1"}
	credential := acapy.Credential{Referent: "cred-1"}

	t.Run("should send the presentation for the exchange of the thread", func(t *testing.T) {
		var sent atomic.Bool
		client := fakeAgent(t, map[string]http.HandlerFunc{
			"/present-proof/records": func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "thread-1", r.URL.Query().Get("thread_id"))
				respond(`{"results":[{"presentation_exchange_id":"pex-1"}]}`)(w, r)
			},
			"/present-proof/records/pex-1/send-presentation": func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodPost, r.Method)
				sent.Store(true)
				respond(`{}`)(w, r)
			},
		})

		err := SendPresentationByID(client, request, credential)

		assert.NoError(t, err)
		assert.True(t, sent.Load())
	})

	t.Run("should return an error instead of panicking when no exchange is found", func(t *testing.T) {
		client := fakeAgent(t, map[string]http.HandlerFunc{
			"/present-proof/records": respond(`{"results":[]}`),
		})

		var err error
		assert.NotPanics(t, func() {
			err = SendPresentationByID(client, request, credential)
		})
		assert.ErrorContains(t, err, "thread-1")
	})

	t.Run("should return an error instead of exiting when the agent is unreachable", func(t *testing.T) {
		err := SendPresentationByID(offlineAgent(), request, credential)

		assert.Error(t, err)
	})
}

func TestGetOrCreateSchema(t *testing.T) {
	attributes := []string{"temperature", "humidity"}

	t.Run("should use the default schema when it is on the ledger", func(t *testing.T) {
		client := fakeAgent(t, map[string]http.HandlerFunc{
			"/schemas/default-1": respond(`{"schema":{"id":"default-1"}}`),
		})

		id, err := GetOrCreateSchema(client, "default-1", "janus-sensors", "1.0", attributes)

		assert.NoError(t, err)
		assert.Equal(t, "default-1", id)
	})

	t.Run("should reuse the schema already created by the issuer", func(t *testing.T) {
		client := fakeAgent(t, map[string]http.HandlerFunc{
			"/schemas/default-1": respond(`{"schema":null}`),
			"/schemas/created":   respond(`{"schema_ids":["own-1"]}`),
		})

		id, err := GetOrCreateSchema(client, "default-1", "janus-sensors", "1.0", attributes)

		assert.NoError(t, err)
		assert.Equal(t, "own-1", id)
	})

	t.Run("should register the schema when there is none", func(t *testing.T) {
		client := fakeAgent(t, map[string]http.HandlerFunc{
			"/schemas/default-1": respond(`{"schema":null}`),
			"/schemas/created":   respond(`{"schema_ids":[]}`),
			"/schemas":           respond(`{"schema_id":"new-1","schema":{"id":"new-1"}}`),
		})

		id, err := GetOrCreateSchema(client, "default-1", "janus-sensors", "1.0", attributes)

		assert.NoError(t, err)
		assert.Equal(t, "new-1", id)
	})

	t.Run("should fail when the issuer agent refuses the schema", func(t *testing.T) {
		client := fakeAgent(t, map[string]http.HandlerFunc{
			"/schemas/default-1": respond(`{"schema":null}`),
			"/schemas/created":   respond(`{"schema_ids":[]}`),
			"/schemas":           func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusBadRequest) },
		})

		_, err := GetOrCreateSchema(client, "default-1", "janus-sensors", "1.0", attributes)

		assert.Error(t, err)
	})
}

func TestCreateCredDefRefused(t *testing.T) {
	client := fakeAgent(t, map[string]http.HandlerFunc{
		"/credential-definitions": func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusBadRequest) },
	})

	_, err := CreateCredDef(client, "missing-schema")

	assert.ErrorContains(t, err, "missing-schema")
}

func TestCreateRequestPresentationForSensor(t *testing.T) {
	var sent acapy.PresentationRequestRequest
	client := fakeAgent(t, map[string]http.HandlerFunc{
		"/present-proof/send-request": func(w http.ResponseWriter, r *http.Request) {
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
			respond(`{}`)(w, r)
		},
	})

	_, err := CreateRequestPresentationForSensor(client, "def-1", "conn-1", "temperature")

	assert.NoError(t, err)
	// a single restriction, so both the issuer definition and the permission are required
	assert.Equal(t, []map[string]string{{
		"cred_def_id":              "def-1",
		"attr::temperature::value": "true",
	}}, sent.ProofRequest.RequestedAttributes["temperature"].Restrictions)
}

func TestVerifyPresentationByID(t *testing.T) {
	exchange := acapy.PresentationExchangeRecord{PresentationExchangeID: "pex-1"}

	t.Run("should return the verified record", func(t *testing.T) {
		client := fakeAgent(t, map[string]http.HandlerFunc{
			"/present-proof/records/pex-1/verify-presentation": respond(`{"verified":"true"}`),
		})

		record, err := VerifyPresentationByID(client, exchange)

		assert.NoError(t, err)
		assert.Equal(t, "true", record.Verified)
	})

	t.Run("should return an error instead of exiting when the agent is unreachable", func(t *testing.T) {
		_, err := VerifyPresentationByID(offlineAgent(), exchange)

		assert.Error(t, err)
	})
}
