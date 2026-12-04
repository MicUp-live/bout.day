package pubsub

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
)

// AppSyncEvents publishes each delta as one IAM-signed HTTP POST to an AppSync Event API, so fan-out needs no connection table or socket server.
type AppSyncEvents struct {
	endpoint string
	region   string
	creds    aws.CredentialsProvider
	client   *http.Client
	signer   *v4.Signer
	now      func() time.Time
}

// NewAppSyncEvents takes the full publish URL, https://{dns.HTTP}/event.
func NewAppSyncEvents(endpoint, region string, creds aws.CredentialsProvider, client *http.Client) *AppSyncEvents {
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	return &AppSyncEvents{endpoint: endpoint, region: region, creds: creds, client: client, signer: v4.NewSigner(), now: time.Now}
}

// WithClock replaces the signing clock, so a contract test can pin the SigV4 date.
func (a *AppSyncEvents) WithClock(now func() time.Time) *AppSyncEvents {
	a.now = now
	return a
}

type publishRequest struct {
	Channel string   `json:"channel"`
	Events  []string `json:"events"`
}

type publishResponse struct {
	Failed []struct {
		Index        int    `json:"index"`
		Code         int    `json:"code"`
		ErrorMessage string `json:"errorMessage"`
	} `json:"failed"`
}

func (a *AppSyncEvents) Publish(ctx context.Context, channel string, delta any) error {
	event, err := json.Marshal(delta)
	if err != nil {
		return err
	}
	body, err := json.Marshal(publishRequest{Channel: channel, Events: []string{string(event)}})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	creds, err := a.creds.Retrieve(ctx)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(body)
	if err := a.signer.SignHTTP(ctx, creds, req, hex.EncodeToString(sum[:]), "appsync", a.region, a.now()); err != nil {
		return err
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("appsync publish to %s: status %d: %s", channel, resp.StatusCode, raw)
	}
	var out publishResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return fmt.Errorf("appsync publish to %s: %w", channel, err)
	}
	if len(out.Failed) > 0 {
		failures := make([]string, len(out.Failed))
		for i, f := range out.Failed {
			failures[i] = fmt.Sprintf("event %d: code %d: %s", f.Index, f.Code, f.ErrorMessage)
		}
		return fmt.Errorf("appsync publish to %s rejected %d event(s): %s", channel, len(out.Failed), strings.Join(failures, "; "))
	}
	return nil
}
