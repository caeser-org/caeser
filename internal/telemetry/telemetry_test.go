package telemetry

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/caeser-org/ceaser/internal/diagnosis"
	"github.com/caeser-org/ceaser/internal/domain"
)

func TestDisabledByDefault(t *testing.T) {
	t.Setenv("CAESER_TELEMETRY_ENDPOINT", "")
	c := FromEnvironment("v0.2.0")
	if c.Enabled() {
		t.Fatal("telemetry enabled without an endpoint")
	}
	if err := c.Emit(context.Background(), Event{Schema: "stale"}); err != nil {
		t.Fatalf("disabled emit returned an error: %v", err)
	}
}

func TestEmitPostsOnlyAnonymousFields(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("content-type = %q", ct)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		if err := json.Unmarshal(body, &got); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	t.Setenv("CAESER_TELEMETRY_ENDPOINT", srv.URL)
	c := FromEnvironment("v0.2.0")
	if !c.Enabled() {
		t.Fatal("telemetry not enabled with endpoint set")
	}
	err := c.Emit(context.Background(), Event{
		Schema:         "stale",
		Classification: "observed_test_failure",
		EvidenceCount:  3,
	})
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	if got["schema"] != SchemaVersion {
		t.Errorf("schema = %v, want %v", got["schema"], SchemaVersion)
	}
	if got["version"] != "v0.2.0" {
		t.Errorf("version = %v", got["version"])
	}
	if got["classification"] != "observed_test_failure" {
		t.Errorf("classification = %v", got["classification"])
	}
	if got["evidence_count"] != float64(3) {
		t.Errorf("evidence_count = %v", got["evidence_count"])
	}
	wantKeys := map[string]bool{
		"schema": true, "version": true, "occurred_at": true, "duration_ms": true,
		"classification": true, "refused": true, "partial": true,
		"evidence_count": true, "candidate_count": true, "primary_found": true,
	}
	if len(got) != len(wantKeys) {
		t.Errorf("payload keys = %v, want exactly %v", keys(got), keys(wantKeys))
	}
	for k := range got {
		if !wantKeys[k] {
			t.Errorf("unexpected payload key %q", k)
		}
	}
}

func TestEventFromReportCarriesNoRepositoryContent(t *testing.T) {
	r := &diagnosis.Report{
		RepoPath:       "/private/secret-repo",
		Command:        []string{"go test -run TopSecretTest ./pkg/private"},
		Classification: "test_failure_observed",
		Refused:        true,
		Partial:        true,
		Evidence: []diagnosis.EvidenceItem{
			{ID: "E-1", Kind: "ci_log", Detail: "private source line with API key XYZ"},
		},
		Candidates: []domain.CandidateLocation{{Location: domain.CodeLocation{FilePath: "private/secret.go"}}},
		LikelyFunction: &diagnosis.LikelyFunction{
			Primary: &diagnosis.LikelyFunctionLead{File: "private/secret.go", Function: "secretFunction"},
		},
	}
	e := EventFromReport(r, "v0.2.0", 1500*time.Millisecond)
	data, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	body := string(data)
	for _, needle := range []string{"secret-repo", "TopSecretTest", "private source line", "API key", "secret.go", "secretFunction", "go test"} {
		if strings.Contains(body, needle) {
			t.Errorf("telemetry payload leaked %q: %s", needle, body)
		}
	}
	if e.DurationMS != 1500 {
		t.Errorf("duration_ms = %d", e.DurationMS)
	}
	if e.EvidenceCount != 1 || e.CandidateCount != 1 {
		t.Errorf("counts = %d/%d", e.EvidenceCount, e.CandidateCount)
	}
	if !e.PrimaryFound || !e.Refused || !e.Partial {
		t.Errorf("flags not copied: %+v", e)
	}
	if e.Classification != "test_failure_observed" {
		t.Errorf("classification = %q", e.Classification)
	}
}

func TestEmitReturnsEndpointErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	t.Setenv("CAESER_TELEMETRY_ENDPOINT", srv.URL)
	if err := FromEnvironment("v0.2.0").Emit(context.Background(), Event{}); err == nil {
		t.Fatal("expected an error for a failing endpoint")
	}
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
