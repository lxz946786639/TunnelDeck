package operations

import (
	"github.com/google/uuid"
)

// PolicyApplyInput is the frozen payload of a certificate_policy_apply operation.
type PolicyApplyInput struct {
	PolicyRevisionID uuid.UUID  `json:"policy_revision_id"`
	CertificateID         uuid.UUID  `json:"certificate_id"`
	ActorID          *uuid.UUID `json:"actor_id,omitempty"`
}

// DisconnectInput is the frozen payload of a session_disconnect operation.
type DisconnectInput struct {
	SessionID uuid.UUID  `json:"session_id"`
	ActorID   *uuid.UUID `json:"actor_id,omitempty"`
}
