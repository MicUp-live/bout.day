package awsapi

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	amzDate          = "20060102T150405Z"
	amzDay           = "20060102"
	unsigned         = "UNSIGNED-PAYLOAD"
	amzContentSHA256 = "X-Amz-Content-Sha256"
)

// objectURL is virtual-hosted style in AWS and path style against a test endpoint.
func (c *Client) objectURL(bucket, key string) string {
	escaped := (&url.URL{Path: "/" + key}).EscapedPath()
	if c.Endpoint != "" {
		return c.Endpoint + "/" + bucket + escaped
	}
	return "https://" + bucket + ".s3." + c.Region + ".amazonaws.com" + escaped
}

func (c *Client) bucketURL(bucket string) string {
	if c.Endpoint != "" {
		return c.Endpoint + "/" + bucket
	}
	return "https://" + bucket + ".s3." + c.Region + ".amazonaws.com/"
}

func (c *Client) PutObject(ctx context.Context, bucket, key, contentType string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.objectURL(bucket, key), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", contentType)
	hash := payloadHash(body)
	req.Header.Set(amzContentSHA256, hash)
	creds, err := c.Creds.Retrieve(ctx)
	if err != nil {
		return err
	}
	if err := c.v4().SignHTTP(ctx, creds, req, hash, "s3", c.Region, c.now()); err != nil {
		return err
	}
	resp, err := c.http().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		return fmt.Errorf("s3 put %s: status %d: %s", key, resp.StatusCode, raw)
	}
	// Drain before close so http.Transport can reuse the keep-alive connection.
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

func (c *Client) GetObject(ctx context.Context, bucket, key string, maxBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.objectURL(bucket, key), nil)
	if err != nil {
		return nil, err
	}
	hash := payloadHash(nil)
	req.Header.Set(amzContentSHA256, hash)
	creds, err := c.Creds.Retrieve(ctx)
	if err != nil {
		return nil, err
	}
	if err := c.v4().SignHTTP(ctx, creds, req, hash, "s3", c.Region, c.now()); err != nil {
		return nil, err
	}
	resp, err := c.http().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, os.ErrNotExist
	}
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		return nil, fmt.Errorf("s3 get %s: status %d: %s", key, resp.StatusCode, raw)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > maxBytes {
		return nil, fmt.Errorf("s3 get %s: object exceeds %d bytes", key, maxBytes)
	}
	return body, nil
}

func (c *Client) DeleteObject(ctx context.Context, bucket, key string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.objectURL(bucket, key), nil)
	if err != nil {
		return err
	}
	hash := payloadHash(nil)
	req.Header.Set(amzContentSHA256, hash)
	creds, err := c.Creds.Retrieve(ctx)
	if err != nil {
		return err
	}
	if err := c.v4().SignHTTP(ctx, creds, req, hash, "s3", c.Region, c.now()); err != nil {
		return err
	}
	resp, err := c.http().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotFound {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		return fmt.Errorf("s3 delete %s: status %d: %s", key, resp.StatusCode, raw)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

// PresignGet is a query-signed GET that downloads as filename and stops working after ttl.
func (c *Client) PresignGet(ctx context.Context, bucket, key, filename string, ttl time.Duration) (string, error) {
	u, err := url.Parse(c.objectURL(bucket, key))
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("X-Amz-Expires", strconv.Itoa(int(ttl.Seconds())))
	if filename != "" {
		q.Set("response-content-disposition", `attachment; filename="`+filename+`"`)
	}
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	creds, err := c.Creds.Retrieve(ctx)
	if err != nil {
		return "", err
	}
	signed, _, err := c.v4().PresignHTTP(ctx, creds, req, unsigned, "s3", c.Region, c.now())
	return signed, err
}

// PresignedPost is the browser-upload form: POST Fields plus a trailing "file" part to URL.
type PresignedPost struct {
	URL    string
	Fields map[string]string
}

// PresignPost pins the key, content type, and size range in the signed policy, so the browser can upload exactly one
// object of the declared type and nothing else.
func (c *Client) PresignPost(ctx context.Context, bucket, key, contentType string, maxBytes int64, ttl time.Duration) (PresignedPost, error) {
	creds, err := c.Creds.Retrieve(ctx)
	if err != nil {
		return PresignedPost{}, err
	}
	now := c.now()
	scope := strings.Join([]string{now.Format(amzDay), c.Region, "s3", "aws4_request"}, "/")
	fields := map[string]string{
		"key": key, "Content-Type": contentType,
		"x-amz-algorithm": "AWS4-HMAC-SHA256", "x-amz-credential": creds.AccessKeyID + "/" + scope, "x-amz-date": now.Format(amzDate),
	}
	if creds.SessionToken != "" {
		fields["x-amz-security-token"] = creds.SessionToken
	}
	conditions := []any{map[string]string{"bucket": bucket}, []any{"content-length-range", 1, maxBytes}}
	for k, v := range fields {
		conditions = append(conditions, map[string]string{k: v})
	}
	policy, err := json.Marshal(map[string]any{"expiration": now.Add(ttl).Format("2006-01-02T15:04:05Z"), "conditions": conditions})
	if err != nil {
		return PresignedPost{}, err
	}
	encoded := base64.StdEncoding.EncodeToString(policy)
	fields["policy"] = encoded
	fields["x-amz-signature"] = hex.EncodeToString(hmacSHA256(signingKey(creds.SecretAccessKey, now.Format(amzDay), c.Region, "s3"), encoded))
	return PresignedPost{URL: c.bucketURL(bucket), Fields: fields}, nil
}

func hmacSHA256(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}

func signingKey(secret, day, region, service string) []byte {
	k := hmacSHA256([]byte("AWS4"+secret), day)
	k = hmacSHA256(k, region)
	k = hmacSHA256(k, service)
	return hmacSHA256(k, "aws4_request")
}
