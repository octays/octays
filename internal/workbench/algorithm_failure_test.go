package workbench

import (
	"fmt"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"octays/internal/sshconn"
)

func TestAlgorithmNegotiationFailureShowsSettingsAndOriginalError(t *testing.T) {
	for _, test := range []struct {
		name     string
		what     string
		role     sshconn.EndpointRole
		category string
		settings string
	}{
		{"direct cipher", "client to server cipher", sshconn.EndpointTarget, "Encryption", "this host’s Advanced > SSH algorithms"},
		{"jump host key", "host key", sshconn.EndpointProxyJump, "Host keys", "jump host tester@jump.example:22 under Advanced > SSH algorithms"},
	} {
		t.Run(test.name, func(t *testing.T) {
			world, options := newWorld(t)
			state := newTestState(t, options)
			fake := connect(t, state, world)
			negotiation := &ssh.AlgorithmNegotiationError{
				What:                test.what,
				SupportedAlgorithms: []string{"local-algorithm"},
				RequestedAlgorithms: []string{"peer-algorithm"},
			}
			err := fmt.Errorf("ssh: handshake failed: %w", negotiation)
			fake.set(func(status *sshconn.Status) {
				status.Phase = sshconn.PhaseFailed
				status.EndpointRole = test.role
				status.Endpoint = sshconn.Endpoint{Host: "jump.example", Port: 22, User: "tester"}
				status.Err = err
			})
			state.Wake()

			session := &state.sessions[0]
			summary := "SSH algorithm negotiation failed (" + test.category + ")."
			for _, want := range []string{summary, test.settings} {
				if !strings.Contains(session.failure, want) {
					t.Errorf("connection failure = %q, missing %q", session.failure, want)
				}
			}
			log := session.term.screen.Text()
			for _, want := range []string{summary, "ssh: handshake failed: ssh: no common algorithm", "local-algorithm", "peer-algorithm", test.settings} {
				if !strings.Contains(log, want) {
					t.Errorf("connection log = %q, missing %q", log, want)
				}
			}
		})
	}
}
