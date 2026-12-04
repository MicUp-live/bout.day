package service

import (
	"strings"
)

// RealtimeRequest is the AppSync Events AWS_LAMBDA authorizer input; Channel is empty for EVENT_CONNECT.
type RealtimeRequest struct {
	Token     string
	Operation string
	Channel   string
}

type RealtimeDecision struct {
	Authorized     bool              `json:"isAuthorized"`
	HandlerContext map[string]string `json:"handlerContext,omitempty"`
	TTLOverride    int               `json:"ttlOverride"`
}

// AuthorizeRealtime runs in cmd/appsync-auth with no database: connect checks signature and expiry only (the channel is
// NULL there), subscribe binds the channel to the token's bout_id and role, and publish is always refused because only
// the API Lambda publishes, over IAM. ttlOverride stays 0 so a cached allow can never cross bouts or outlive a revoke.
func (s *Service) AuthorizeRealtime(req RealtimeRequest) RealtimeDecision {
	deny := RealtimeDecision{}
	token, _ := strings.CutPrefix(req.Token, "Bearer ")
	claims, err := s.tokens.verify(token, s.now(), s.maxFuture)
	if err != nil {
		return deny
	}
	allow := RealtimeDecision{Authorized: true, HandlerContext: map[string]string{"bout_id": claims.BoutID, "role": claims.Role}}
	switch req.Operation {
	case "EVENT_CONNECT":
		return allow
	case "EVENT_SUBSCRIBE":
		parts := strings.Split(req.Channel, "/")
		if len(parts) != 3 || parts[0] != "" || parts[2] != claims.BoutID {
			return deny
		}
		switch parts[1] {
		case "public", "nso":
			return allow
		case "hnso":
			if claims.Role == RoleHNSO {
				return allow
			}
		}
	}
	return deny
}
