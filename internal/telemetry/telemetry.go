// Package telemetry sends opt-in, anonymous process counters for a completed
// diagnosis. It never sends repository paths, commands, source, logs, evidence
// detail, model output or any user identifier.
package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/caeser-org/ceaser/internal/diagnosis"
)

// SchemaVersion identifies the event payload shape.
const SchemaVersion = "caeser.telemetry/v1"

const defaultTimeout = 3 * time.Second

// Event is the entire telemetry payload. Adding a field requires a schema bump
// because collectors rely on this exact, content-free shape.
type Event struct {
	Schema         string    `json:"schema"`
	Version        string    `json:"version"`
	OccurredAt     time.Time `json:"occurred_at"`
	DurationMS     int64     `json:"duration_ms"`
	Classification string    `json:"classification"`
	Refused        bool      `json:"refused"`
	Partial        bool      `json:"partial"`
	EvidenceCount  int       `json:"evidence_count"`
	CandidateCount int       `json:"candidate_count"`
	PrimaryFound   bool      `json:"primary_found"`
}

// Client posts events when an endpoint is configured. A zero-value Client is a
// no-op, so telemetry is off unless explicitly enabled.
type Client struct {
	endpoint string
	version  string
	http     *http.Client
}

// FromEnvironment enables telemetry only when CAESER_TELEMETRY_ENDPOINT is set.
// Nothing is sent otherwise, and no evidence content is read from the
// environment.
func FromEnvironment(version string) *Client {
	endpoint := strings.TrimSpace(os.Getenv("CAESER_TELEMETRY_ENDPOINT"))
	if endpoint == "" {
		return &Client{}
	}
	return &Client{endpoint: endpoint, version: version, http: &http.Client{Timeout: defaultTimeout}}
}

// Enabled reports whether an endpoint was configured.
func (c *Client) Enabled() bool { return c != nil && c.endpoint != "" }

// EventFromReport reduces a report to anonymous counters. It deliberately
// copies no strings from the report other than the classification label.
func EventFromReport(r *diagnosis.Report, version string, duration time.Duration) Event {
	e := Event{
		Schema:     SchemaVersion,
		Version:    version,
		OccurredAt: time.Now().UTC(),
		DurationMS: duration.Milliseconds(),
	}
	if r == nil {
		return e
	}
	e.Classification = string(r.Classification)
	e.Refused = r.Refused
	e.Partial = r.Partial
	e.EvidenceCount = len(r.Evidence)
	e.CandidateCount = len(r.Candidates)
	e.PrimaryFound = r.LikelyFunction != nil && r.LikelyFunction.Primary != nil
	return e
}

// Emit sends one event. It is a no-op when telemetry is disabled. Delivery
// failures are returned to the caller but never change the diagnosis result.
func (c *Client) Emit(ctx context.Context, e Event) error {
	if !c.Enabled() {
		return nil
	}
	e.Schema = SchemaVersion
	e.Version = c.version
	body, err := json.Marshal(e)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("telemetry endpoint returned %d", resp.StatusCode)
	}
	return nil
}
