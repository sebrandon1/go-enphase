package lib

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
)

// EnvoyInfo is the identity an Envoy reports at /info (no authentication needed).
type EnvoyInfo struct {
	Serial     string `json:"serial"`
	PartNumber string `json:"part_number"`
	// Software is the firmware version, e.g. "D8.2.4225".
	Software string `json:"software"`
	// Metered is true when the gateway has an integrated meter.
	Metered bool `json:"metered"`
	// Time is the gateway's clock (unix seconds), used to detect clock skew.
	Time int64 `json:"time"`
	// Address is the host (and port, if not 443) the info was read from.
	Address string `json:"address"`
}

type envoyInfoXML struct {
	Time   int64 `xml:"time"`
	Device struct {
		SN       string `xml:"sn"`
		PN       string `xml:"pn"`
		Software string `xml:"software"`
		IMeter   bool   `xml:"imeter"`
	} `xml:"device"`
}

// ParseEnvoyInfo decodes the /info XML document.
func ParseEnvoyInfo(body []byte) (*EnvoyInfo, error) {
	var doc envoyInfoXML
	if err := xml.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("failed to parse envoy info: %w", err)
	}
	if doc.Device.SN == "" {
		return nil, fmt.Errorf("envoy info has no serial number")
	}
	return &EnvoyInfo{
		Serial:     doc.Device.SN,
		PartNumber: doc.Device.PN,
		Software:   doc.Device.Software,
		Metered:    doc.Device.IMeter,
		Time:       doc.Time,
	}, nil
}

// GetEnvoyInfo reads the Envoy's unauthenticated /info document.
func (c *Client) GetEnvoyInfo() (*EnvoyInfo, error) {
	return c.GetEnvoyInfoCtx(context.Background())
}

// GetEnvoyInfoCtx reads the Envoy's unauthenticated /info document, respecting
// the provided context.
func (c *Client) GetEnvoyInfoCtx(ctx context.Context) (*EnvoyInfo, error) {
	body, err := c.GetEnvoyRawCtx(ctx, "/info")
	if err != nil {
		return nil, err
	}
	info, err := ParseEnvoyInfo(body)
	if err != nil {
		return nil, err
	}
	info.Address = c.EnvoyIP
	return info, nil
}

// envoyInfoNoRetry reads /info with a single attempt (no retry/backoff), for
// scanning where most hosts are expected not to answer.
func (c *Client) envoyInfoNoRetry(ctx context.Context) (*EnvoyInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+c.EnvoyIP+"/info", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer drainAndClose(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxRawBodyBytes))
	if err != nil {
		return nil, err
	}
	info, err := ParseEnvoyInfo(body)
	if err != nil {
		return nil, err
	}
	info.Address = c.EnvoyIP
	return info, nil
}
