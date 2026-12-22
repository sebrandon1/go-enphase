package lib

import "context"

// GetProductionMeterReadings returns production meter readings for a system.
func (c *Client) GetProductionMeterReadings(systemID string) ([]MeterReading, error) {
	return c.GetProductionMeterReadingsCtx(context.Background(), systemID)
}

// GetProductionMeterReadingsCtx returns production meter readings for a system,
// respecting the provided context.
func (c *Client) GetProductionMeterReadingsCtx(ctx context.Context, systemID string) ([]MeterReading, error) {
	if err := validateSystemID(systemID); err != nil {
		return nil, err
	}
	var result meterReadingsResponse
	err := c.cloudGetCtx(ctx, CloudBaseURL+"/api/v4/systems/"+systemID+"/production_meter_readings", &result)
	if err != nil {
		return nil, err
	}
	return result.MeterReadings, nil
}

func dateParams(startDate, endDate string) map[string]string {
	params := map[string]string{}
	if startDate != "" {
		params["start_date"] = startDate
	}
	if endDate != "" {
		params["end_date"] = endDate
	}
	return params
}

// GetEnergyLifetime returns lifetime energy production data.
func (c *Client) GetEnergyLifetime(systemID, startDate, endDate string) (*EnergyLifetime, error) {
	return c.GetEnergyLifetimeCtx(context.Background(), systemID, startDate, endDate)
}

// GetEnergyLifetimeCtx returns lifetime energy production data, respecting the
// provided context.
func (c *Client) GetEnergyLifetimeCtx(ctx context.Context, systemID, startDate, endDate string) (*EnergyLifetime, error) {
	if err := validateSystemID(systemID); err != nil {
		return nil, err
	}
	var result EnergyLifetime
	err := c.cloudGetWithParamsCtx(
		ctx,
		CloudBaseURL+"/api/v4/systems/"+systemID+"/energy_lifetime",
		dateParams(startDate, endDate),
		&result,
	)
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// GetConsumptionLifetime returns lifetime energy consumption data.
func (c *Client) GetConsumptionLifetime(systemID, startDate, endDate string) (*ConsumptionLifetime, error) {
	return c.GetConsumptionLifetimeCtx(context.Background(), systemID, startDate, endDate)
}

// GetConsumptionLifetimeCtx returns lifetime energy consumption data, respecting the
// provided context.
func (c *Client) GetConsumptionLifetimeCtx(ctx context.Context, systemID, startDate, endDate string) (*ConsumptionLifetime, error) {
	if err := validateSystemID(systemID); err != nil {
		return nil, err
	}
	var result ConsumptionLifetime
	err := c.cloudGetWithParamsCtx(
		ctx,
		CloudBaseURL+"/api/v4/systems/"+systemID+"/consumption_lifetime",
		dateParams(startDate, endDate),
		&result,
	)
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// GetEnergyImportLifetime returns daily grid import (Wh); it needs a consumption meter.
func (c *Client) GetEnergyImportLifetime(systemID, startDate, endDate string) (*EnergyImportLifetime, error) {
	return c.GetEnergyImportLifetimeCtx(context.Background(), systemID, startDate, endDate)
}

// GetEnergyImportLifetimeCtx is GetEnergyImportLifetime with a context.
func (c *Client) GetEnergyImportLifetimeCtx(ctx context.Context, systemID, startDate, endDate string) (*EnergyImportLifetime, error) {
	if err := validateSystemID(systemID); err != nil {
		return nil, err
	}
	var result EnergyImportLifetime
	if err := c.cloudGetWithParamsCtx(ctx, CloudBaseURL+"/api/v4/systems/"+systemID+"/energy_import_lifetime", dateParams(startDate, endDate), &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// GetEnergyExportLifetime returns daily grid export (Wh); it needs a consumption meter.
func (c *Client) GetEnergyExportLifetime(systemID, startDate, endDate string) (*EnergyExportLifetime, error) {
	return c.GetEnergyExportLifetimeCtx(context.Background(), systemID, startDate, endDate)
}

// GetEnergyExportLifetimeCtx is GetEnergyExportLifetime with a context.
func (c *Client) GetEnergyExportLifetimeCtx(ctx context.Context, systemID, startDate, endDate string) (*EnergyExportLifetime, error) {
	if err := validateSystemID(systemID); err != nil {
		return nil, err
	}
	var result EnergyExportLifetime
	if err := c.cloudGetWithParamsCtx(ctx, CloudBaseURL+"/api/v4/systems/"+systemID+"/energy_export_lifetime", dateParams(startDate, endDate), &result); err != nil {
		return nil, err
	}
	return &result, nil
}
