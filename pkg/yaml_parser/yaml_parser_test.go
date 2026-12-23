package yaml_parser

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func completeAgent() Agent {
	agent := Agent{Hostname: "pi@10.0.0.1", Sensors: []string{"humidity"}}
	agent.Broker.IP = "10.0.0.2"
	agent.Broker.ID = "a1"
	agent.Broker.Username = "admin"
	agent.Broker.Password = "admin"
	return agent
}

func TestCheckAgentRequiredFields(t *testing.T) {

	t.Run("should pass if every field is filled", func(t *testing.T) {
		assert.NoError(t, checkAgentRequiredFields(completeAgent()))
	})

	t.Run("should name broker.ip when the ip is missing", func(t *testing.T) {
		agent := completeAgent()
		agent.Broker.IP = ""

		assert.ErrorContains(t, checkAgentRequiredFields(agent), "[broker.ip]")
	})

	t.Run("should name broker.id when the id is missing", func(t *testing.T) {
		agent := completeAgent()
		agent.Broker.ID = ""

		assert.ErrorContains(t, checkAgentRequiredFields(agent), "[broker.id]")
	})
}
