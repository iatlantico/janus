package agent_deploy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestGenerateSeed(t *testing.T) {
	seen := map[string]bool{}

	for i := 0; i < 100; i++ {
		seed, err := GenerateSeed()

		assert.NoError(t, err)
		assert.Regexp(t, "^[a-zA-Z0-9]{32}$", seed)
		assert.False(t, seen[seed], "seed generated twice")
		seen[seed] = true
	}
}

// The CLI logs the agent info as json
func TestComposeInfoJSONHidesSeed(t *testing.T) {
	parsed, err := json.Marshal(ComposeInfo{Name: "holder", Seed: "secret-seed"})

	assert.NoError(t, err)
	assert.Contains(t, string(parsed), "holder")
	assert.NotContains(t, string(parsed), "secret-seed")
}

func TestRegisterDID(t *testing.T) {

	t.Run("should return the registered did", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, http.MethodPost, r.Method)
			assert.Equal(t, "/register", r.URL.Path)
			w.Write([]byte(`{"did":"did-1"}`))
		}))
		defer server.Close()

		did, err := RegisterDID("seed", server.URL)

		assert.NoError(t, err)
		assert.Equal(t, "did-1", did)
	})

	// Without the status check, a refusal would be reported as a decoding error or an empty DID
	t.Run("should report the status when the ledger refuses the registration", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusMethodNotAllowed)
		}))
		defer server.Close()

		_, err := RegisterDID("seed", server.URL)

		assert.ErrorContains(t, err, "405")
	})
}
