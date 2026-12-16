package telemetry

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"runtime"
	"runtime/debug"
	"sync"
	"time"

	"github.com/redhat-developer/mapt/pkg/util/logging"
)

const (
	sendTimeout   = 2 * time.Second
	maxErrorChars = 512
)

type Event struct {
	InstallID string
	Version   string
	Command   string
	// Success reports whether the command completed without an error; Error
	// carries the error message on failure, truncated to maxErrorChars.
	Success bool
	Error   string
	// DurationMs is how long the command took to run.
	DurationMs int64
	// SpotRequested describes the spot flags the user passed; it is nil when
	// the command either has no spot flags or did not request spot machines.
	SpotRequested *SpotRequested
	// SpotResult carries the spot selection made for this run; it is nil when
	// no spot allocation completed.
	SpotResult *SpotResult
}

// SpotRequested holds the spot settings a run asked for.
type SpotRequested struct {
	Tolerance       string
	IncreaseRate    int
	ExcludedRegions []string
}

// SpotResult holds the spot selection mapt made on the user's behalf: the bid
// price (observed spot price plus the increase rate), the machine types it may
// use, and where they run.
type SpotResult struct {
	Price         float64
	InstanceTypes []string
	Region        string
	AZ            string
}

type posthogEvent struct {
	APIKey     string         `json:"api_key"`
	Event      string         `json:"event"`
	DistinctID string         `json:"distinct_id"`
	Properties map[string]any `json:"properties"`
	Timestamp  string         `json:"timestamp"`
}

func (c *Client) Emit(event Event) <-chan struct{} {
	if event.SpotResult == nil {
		event.SpotResult = takeSpotResult()
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.send(event)
	}()
	return done
}

func (c *Client) Wait(done <-chan struct{}, timeout time.Duration) {
	if done == nil {
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}

// version is injected at build time by the Makefile via
// -ldflags "-X .../pkg/telemetry.version=<VERSION>", mirroring the version
// variables of the other integrations. When unset (plain `go build`), Version
// falls back to the module version from build info.
var version = ""

func Version() string {
	if version != "" {
		return version
	}
	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Version == "" || info.Main.Version == "(devel)" {
		return "dev"
	}
	return info.Main.Version
}

// eventProperties builds the PostHog properties for one run: the base
// identity fields, the run outcome, and the spot data when a run asked for
// spot machines. Error messages are truncated so a failing run cannot ship an
// unbounded payload.
func eventProperties(event Event) map[string]any {
	properties := map[string]any{
		"mapt_version": event.Version,
		"command":      event.Command,
		"result":       "failure",
		"duration_ms":  event.DurationMs,
		"os":           runtime.GOOS,
		"arch":         runtime.GOARCH,
		// PostHog reads the client IP from every capture request and uses
		// it for GeoIP enrichment by default; disable it so no location
		// data is derived from users' network addresses.
		"$geoip_disable": true,
	}
	if event.Success {
		properties["result"] = "success"
	} else if event.Error != "" {
		properties["error"] = truncate(event.Error, maxErrorChars)
	}
	if event.SpotRequested != nil {
		properties["spot"] = true
		properties["spot_eviction_tolerance"] = event.SpotRequested.Tolerance
		properties["spot_increase_rate"] = event.SpotRequested.IncreaseRate
		if len(event.SpotRequested.ExcludedRegions) > 0 {
			properties["spot_excluded_regions"] = event.SpotRequested.ExcludedRegions
		}
	}
	if event.SpotResult != nil {
		properties["spot_price"] = event.SpotResult.Price
		if len(event.SpotResult.InstanceTypes) > 0 {
			properties["spot_instance_types"] = event.SpotResult.InstanceTypes
		}
		if event.SpotResult.Region != "" {
			properties["spot_region"] = event.SpotResult.Region
		}
		if event.SpotResult.AZ != "" {
			properties["spot_az"] = event.SpotResult.AZ
		}
	}
	return properties
}

func truncate(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "…"
}

// pendingSpot holds the spot selection of the run in progress. Providers
// record it right after a successful spot allocation; the next Emit consumes
// it, so the data rides the end-of-run event.
var pendingSpot struct {
	sync.Mutex
	result *SpotResult
}

// SetSpotResult records the spot selection for the run in progress.
func SetSpotResult(result SpotResult) {
	pendingSpot.Lock()
	defer pendingSpot.Unlock()
	pendingSpot.result = &result
}

func takeSpotResult() *SpotResult {
	pendingSpot.Lock()
	defer pendingSpot.Unlock()
	result := pendingSpot.result
	pendingSpot.result = nil
	return result
}

func (c *Client) send(event Event) {
	payload := posthogEvent{
		APIKey:     c.apiKey,
		Event:      "mapt.execution",
		DistinctID: event.InstallID,
		Properties: eventProperties(event),
		Timestamp:  time.Now().UTC().Format(time.RFC3339),
	}
	data, err := json.Marshal(payload)
	if err != nil {
		logging.Debugf("telemetry delivery failed: %v", err)
		return
	}
	request, err := http.NewRequest(http.MethodPost, c.endpoint, bytes.NewReader(data))
	if err != nil {
		logging.Debugf("telemetry delivery failed: %v", err)
		return
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := c.httpClient.Do(request)
	if err != nil {
		logging.Debugf("telemetry delivery failed: %v", err)
		return
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		logging.Debugf("telemetry delivery failed: HTTP status %s", fmt.Sprint(response.Status))
	}
}
