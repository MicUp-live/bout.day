// Package awsapi makes the few AWS calls JamLine needs (SSM, SQS, S3) as SigV4-signed HTTP requests, so the Lambdas
// carry no service SDK modules beyond the signer the AppSync publisher already uses.
package awsapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
)

// EnvCredentials reads the AWS_* variables the Lambda runtime sets for the function's execution role.
var EnvCredentials = aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
	creds := aws.Credentials{
		AccessKeyID: os.Getenv("AWS_ACCESS_KEY_ID"), SecretAccessKey: os.Getenv("AWS_SECRET_ACCESS_KEY"),
		SessionToken: os.Getenv("AWS_SESSION_TOKEN"), Source: "environment",
	}
	if creds.AccessKeyID == "" || creds.SecretAccessKey == "" {
		return aws.Credentials{}, errors.New("AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY are not set")
	}
	return creds, nil
})

type Client struct {
	Region string
	Creds  aws.CredentialsProvider
	HTTP   *http.Client
	Now    func() time.Time
	// Endpoint overrides https://{service}.{region}.amazonaws.com for tests; S3 uses it as a path-style base.
	Endpoint string
	signer   *v4.Signer
}

func New(region string, creds aws.CredentialsProvider) *Client {
	return &Client{Region: region, Creds: creds}
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now().UTC()
	}
	return time.Now().UTC()
}

var defaultHTTPClient = &http.Client{Timeout: 10 * time.Second}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return defaultHTTPClient
}

func (c *Client) v4() *v4.Signer {
	if c.signer == nil {
		c.signer = v4.NewSigner()
	}
	return c.signer
}

func (c *Client) endpoint(service string) string {
	if c.Endpoint != "" {
		return c.Endpoint
	}
	return "https://" + service + "." + c.Region + ".amazonaws.com"
}

func payloadHash(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// jsonCall is the awsJson protocol shared by SSM and SQS: one POST with an X-Amz-Target naming the operation.
func (c *Client) jsonCall(ctx context.Context, service, contentType, target string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint(service)+"/", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-Amz-Target", target)
	creds, err := c.Creds.Retrieve(ctx)
	if err != nil {
		return err
	}
	if err := c.v4().SignHTTP(ctx, creds, req, payloadHash(body), service, c.Region, c.now()); err != nil {
		return err
	}
	resp, err := c.http().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: status %d: %s", target, resp.StatusCode, raw)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

// Parameter reads one SSM parameter, decrypting SecureStrings with the account's default key.
func (c *Client) Parameter(ctx context.Context, name string) (string, error) {
	var out struct {
		Parameter struct {
			Value string `json:"Value"`
		} `json:"Parameter"`
	}
	in := map[string]any{"Name": name, "WithDecryption": true}
	if err := c.jsonCall(ctx, "ssm", "application/x-amz-json-1.1", "AmazonSSM.GetParameter", in, &out); err != nil {
		return "", err
	}
	return out.Parameter.Value, nil
}

func (c *Client) SendMessage(ctx context.Context, queueURL, body string) error {
	in := map[string]string{"QueueUrl": queueURL, "MessageBody": body}
	return c.jsonCall(ctx, "sqs", "application/x-amz-json-1.0", "AmazonSQS.SendMessage", in, nil)
}
