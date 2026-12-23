package mqtt_pub

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestClientIDIsUniquePerDevice(t *testing.T) {
	first := newClientOptions(BrokerCredentials{Ip: "10.0.0.1", Username: "admin:a1", Password: "x"})
	second := newClientOptions(BrokerCredentials{Ip: "10.0.0.1", Username: "admin:b2", Password: "x"})

	assert.Equal(t, "admin:a1", first.ClientID)
	assert.Equal(t, "admin:b2", second.ClientID)
	assert.Equal(t, "10.0.0.1:1883", first.Servers[0].Host)
}
