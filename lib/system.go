package lib

import "context"

// ListSystems returns all systems accessible to the authenticated user.
func (c *Client) ListSystems() ([]System, error) {
	return c.ListSystemsCtx(context.Background())
}

// ListSystemsCtx returns all systems accessible to the authenticated user,
// respecting the provided context.
func (c *Client) ListSystemsCtx(ctx context.Context) ([]System, error) {
	var result systemsResponse
	err := c.cloudGetCtx(ctx, CloudBaseURL+"/api/v4/systems", &result)
	if err != nil {
		return nil, err
	}
	return result.Systems, nil
}

// GetSystem returns details for a specific system.
func (c *Client) GetSystem(systemID string) (*System, error) {
	return c.GetSystemCtx(context.Background(), systemID)
}

// GetSystemCtx returns details for a specific system, respecting the provided context.
func (c *Client) GetSystemCtx(ctx context.Context, systemID string) (*System, error) {
	if err := validateSystemID(systemID); err != nil {
		return nil, err
	}
	var system System
	err := c.cloudGetCtx(ctx, CloudBaseURL+"/api/v4/systems/"+systemID, &system)
	if err != nil {
		return nil, err
	}
	return &system, nil
}

// GetSystemSummary returns the production summary for a system.
func (c *Client) GetSystemSummary(systemID string) (*SystemSummary, error) {
	return c.GetSystemSummaryCtx(context.Background(), systemID)
}

// GetSystemSummaryCtx returns the production summary for a system, respecting the
// provided context.
func (c *Client) GetSystemSummaryCtx(ctx context.Context, systemID string) (*SystemSummary, error) {
	if err := validateSystemID(systemID); err != nil {
		return nil, err
	}
	var summary SystemSummary
	err := c.cloudGetCtx(ctx, CloudBaseURL+"/api/v4/systems/"+systemID+"/summary", &summary)
	if err != nil {
		return nil, err
	}
	return &summary, nil
}

// ListDevices returns all devices for a system (microinverters, gateways, meters, relays, batteries).
func (c *Client) ListDevices(systemID string) ([]Device, error) {
	return c.ListDevicesCtx(context.Background(), systemID)
}

// ListDevicesCtx returns devices for a system, respecting the provided context.
func (c *Client) ListDevicesCtx(ctx context.Context, systemID string) ([]Device, error) {
	if err := validateSystemID(systemID); err != nil {
		return nil, err
	}
	var result devicesResponse
	err := c.cloudGetCtx(ctx, CloudBaseURL+"/api/v4/systems/"+systemID+"/devices", &result)
	if err != nil {
		return nil, err
	}
	return result.all(), nil
}

// GetLatestTelemetry returns the latest telemetry reading for a system with a
// single API call.
func (c *Client) GetLatestTelemetry(systemID string) (*LatestTelemetry, error) {
	return c.GetLatestTelemetryCtx(context.Background(), systemID)
}

// GetLatestTelemetryCtx returns the latest telemetry reading for a system,
// respecting the provided context.
func (c *Client) GetLatestTelemetryCtx(ctx context.Context, systemID string) (*LatestTelemetry, error) {
	if err := validateSystemID(systemID); err != nil {
		return nil, err
	}

	var telemetry LatestTelemetry
	err := c.cloudGetCtx(ctx, CloudBaseURL+"/api/v4/systems/"+systemID+"/latest_telemetry", &telemetry)
	if err != nil {
		return nil, err
	}
	return &telemetry, nil
}
