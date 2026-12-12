package service

import (
	"encoding/json"
	"strings"
	"time"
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
		if len(parts) != 3 || parts[0] != "" || (parts[2] != ChannelSegment(claims.BoutID) && parts[2] != claims.BoutID) {
			return deny
		}
		switch parts[1] {
		case "public":
			return allow
		case "nso":
			// Station lock and revoke events carry official names; coaches only ever need /public.
			if !isCoachRole(claims.Role) {
				return allow
			}
		case "hnso":
			if claims.Role == RoleHNSO {
				return allow
			}
		}
	}
	return deny
}

// RealtimeAuthorizer is AuthorizeRealtime without a repository, for the cmd/appsync-auth Lambda.
type RealtimeAuthorizer struct{ s *Service }

func NewRealtimeAuthorizer(key []byte, previous ...[]byte) (*RealtimeAuthorizer, error) {
	tokens, err := newTokenSigner(key, previous...)
	if err != nil {
		return nil, err
	}
	return &RealtimeAuthorizer{s: &Service{tokens: tokens, now: time.Now, maxFuture: defaultMaxFutureDrift}}, nil
}

// HandleEvent takes the raw AppSync Events authorizer event; a malformed event is a deny rather than an error, which
// AppSync would surface to the client as a server failure.
func (a *RealtimeAuthorizer) HandleEvent(raw []byte) RealtimeDecision {
	var in struct {
		AuthorizationToken string `json:"authorizationToken"`
		RequestContext     struct {
			Operation string `json:"operation"`
			Channel   string `json:"channel"`
		} `json:"requestContext"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return RealtimeDecision{}
	}
	return a.s.AuthorizeRealtime(RealtimeRequest{Token: in.AuthorizationToken, Operation: in.RequestContext.Operation, Channel: in.RequestContext.Channel})
}
