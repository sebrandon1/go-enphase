package export

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"
)

// PVOutputURL is the addstatus endpoint; tests replace it.
var PVOutputURL = "https://pvoutput.org/service/r2/addstatus.jsp"

// MinPVOutputInterval is the shortest gap between uploads. PVOutput's free
// tier allows 60 requests an hour and status intervals of 5 minutes or more.
const MinPVOutputInterval = 5 * time.Minute

// PVOutput uploads live status. Writes closer together than MinInterval are
// skipped (not errors) to respect the rate cap.
type PVOutput struct {
	APIKey, SystemID string
	MinInterval      time.Duration
	p                *poster

	mu   sync.Mutex
	last time.Time
}

// NewPVOutput validates the credentials.
func NewPVOutput(apiKey, systemID string, c *http.Client) (*PVOutput, error) {
	if apiKey == "" || systemID == "" {
		return nil, errors.New("pvoutput needs ENPHASE_PVOUTPUT_API_KEY and ENPHASE_PVOUTPUT_SYSTEM_ID")
	}
	return &PVOutput{APIKey: apiKey, SystemID: systemID, MinInterval: MinPVOutputInterval, p: newPoster(c)}, nil
}

// Name implements Sink.
func (*PVOutput) Name() string { return "pvoutput" }

// Close implements Sink.
func (*PVOutput) Close() error { return nil }

// Write uploads generation (v1 energy Wh, v2 power W) and, when known,
// consumption power (v4). The timestamp is the snapshot's own local time.
func (p *PVOutput) Write(ctx context.Context, s Snapshot) error {
	p.mu.Lock()
	if !p.last.IsZero() && s.Time.Sub(p.last) < p.MinInterval {
		p.mu.Unlock()
		return nil
	}
	p.mu.Unlock()

	v := url.Values{}
	v.Set("d", s.Time.Format("20060102"))
	v.Set("t", s.Time.Format("15:04"))
	v.Set("v1", strconv.FormatFloat(s.EnergyTodayWh, 'f', 0, 64))
	v.Set("v2", strconv.FormatFloat(s.ProductionW, 'f', 0, 64))
	if s.ConsumptionW != nil {
		v.Set("v4", strconv.FormatFloat(*s.ConsumptionW, 'f', 0, 64))
	}
	err := p.p.do(ctx, PVOutputURL, "application/x-www-form-urlencoded", v.Encode(), map[string]string{
		"X-Pvoutput-Apikey": p.APIKey, "X-Pvoutput-SystemId": p.SystemID})
	if err == nil {
		p.mu.Lock()
		p.last = s.Time
		p.mu.Unlock()
	}
	return err
}
