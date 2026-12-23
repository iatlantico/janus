package agent_deploy

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log"
	"math/big"
	"net/http"
)

type registerDIDRequest struct {
	Alias string `json:"alias"`
	Seed  string `json:"seed"`
	Role  string `json:"role"`
	DID   string `json:"did"`
}

type RegisterDIDResponse struct {
	DID    string `json:"did"`
	Seed   string `json:"seed"`
	Verkey string `json:"verkey"`
}

// GenerateSeed creates the 32 characters wallet seed, from which the agent keys are derived
func GenerateSeed() (string, error) {
	charset := "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	length := 32

	b := make([]byte, length)
	for i := range b {
		index, err := rand.Int(rand.Reader, big.NewInt(int64(len(charset))))
		if err != nil {
			return "", err
		}
		b[i] = charset[index.Int64()]
	}
	return string(b), nil
}

func RegisterDID(seed, ledgerURL string) (string, error) {
	request := registerDIDRequest{
		Alias: "",
		Seed:  seed,
		Role:  "ENDORSER",
	}

	var response RegisterDIDResponse

	body, err := json.Marshal(request)
	if err != nil {
		return "", err
	}

	resp, err := http.Post(ledgerURL+"/register", "application/json", bytes.NewBuffer(body))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("ledger refused the DID registration with status %d", resp.StatusCode)
	}

	err = json.NewDecoder(resp.Body).Decode(&response)
	if err != nil {
		return "", err
	}

	return response.DID, err
}

func ProvideDid() (seed, did string) {
	seed, err := GenerateSeed()
	if err != nil {
		log.Fatal(err)
	}

	// Register DID
	did, err = RegisterDID(seed, "https://dev.bcovrin.vonx.io")
	if err != nil {
		log.Fatal(err)
	}

	return
}
