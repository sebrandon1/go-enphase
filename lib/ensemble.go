package lib

import (
	"context"
	"errors"
	"fmt"

	"github.com/sebrandon1/go-toolbox/httpx"
)

// ErrUnsupportedFirmware is returned (wrapped) when a local endpoint does not
// exist on this gateway: no battery system, or firmware that predates it.
var ErrUnsupportedFirmware = errors.New("not available on this gateway")

// Ensemble and live-data paths on the local Envoy.
const (
	pathEnsembleInventory = "/ivp/ensemble/inventory"
	pathEnsemblePower     = "/ivp/ensemble/power"
	pathEnsembleSecCtrl   = "/ivp/ensemble/secctrl"
	pathEnsembleRelay     = "/ivp/ensemble/relay"
	pathLiveDataStatus    = "/ivp/livedata/status"
	pathTariff            = "/admin/lib/tariff"
)

// envoyGetOptional fetches a local endpoint and turns a 404 into ErrUnsupportedFirmware.
func (c *Client) envoyGetOptional(ctx context.Context, path string, out any) error {
	if err := c.checkEnvoyIP(); err != nil {
		return err
	}
	err := c.envoyGetCtx(ctx, "https://"+c.EnvoyIP+path, out)
	if err != nil && httpx.IsNotFound(err) {
		return fmt.Errorf("%s: %w", path, ErrUnsupportedFirmware)
	}
	return err
}

// GetEnsembleInventory returns the Ensemble device inventory (batteries, relays).
func (c *Client) GetEnsembleInventory() ([]EnsembleInventoryGroup, error) {
	return c.GetEnsembleInventoryCtx(context.Background())
}

// GetEnsembleInventoryCtx returns the Ensemble device inventory, respecting the context.
func (c *Client) GetEnsembleInventoryCtx(ctx context.Context) ([]EnsembleInventoryGroup, error) {
	var out []EnsembleInventoryGroup
	if err := c.envoyGetOptional(ctx, pathEnsembleInventory, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// GetEnsemblePower returns per-battery instantaneous power.
func (c *Client) GetEnsemblePower() (*EnsemblePower, error) {
	return c.GetEnsemblePowerCtx(context.Background())
}

// GetEnsemblePowerCtx returns per-battery instantaneous power, respecting the context.
func (c *Client) GetEnsemblePowerCtx(ctx context.Context) (*EnsemblePower, error) {
	var out EnsemblePower
	if err := c.envoyGetOptional(ctx, pathEnsemblePower, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetEnsembleSecCtrl returns aggregate state of charge and backup settings.
func (c *Client) GetEnsembleSecCtrl() (*EnsembleSecCtrl, error) {
	return c.GetEnsembleSecCtrlCtx(context.Background())
}

// GetEnsembleSecCtrlCtx returns aggregate state of charge, respecting the context.
func (c *Client) GetEnsembleSecCtrlCtx(ctx context.Context) (*EnsembleSecCtrl, error) {
	var out EnsembleSecCtrl
	if err := c.envoyGetOptional(ctx, pathEnsembleSecCtrl, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetEnsembleRelay returns the grid relay state.
func (c *Client) GetEnsembleRelay() (*EnsembleRelay, error) {
	return c.GetEnsembleRelayCtx(context.Background())
}

// GetEnsembleRelayCtx returns the grid relay state, respecting the context.
func (c *Client) GetEnsembleRelayCtx(ctx context.Context) (*EnsembleRelay, error) {
	var out EnsembleRelay
	if err := c.envoyGetOptional(ctx, pathEnsembleRelay, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetLiveDataStatus returns live power flows and relay state.
func (c *Client) GetLiveDataStatus() (*LiveDataStatus, error) {
	return c.GetLiveDataStatusCtx(context.Background())
}

// GetLiveDataStatusCtx returns live power flows and relay state, respecting the context.
func (c *Client) GetLiveDataStatusCtx(ctx context.Context) (*LiveDataStatus, error) {
	var out LiveDataStatus
	if err := c.envoyGetOptional(ctx, pathLiveDataStatus, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetStorageSettings returns the battery settings from the Envoy tariff. The
// endpoint can require an installer-level token on newer firmware.
func (c *Client) GetStorageSettings() (*StorageSettings, error) {
	return c.GetStorageSettingsCtx(context.Background())
}

// GetStorageSettingsCtx returns the battery settings, respecting the context.
func (c *Client) GetStorageSettingsCtx(ctx context.Context) (*StorageSettings, error) {
	var out struct {
		Tariff struct {
			StorageSettings *StorageSettings `json:"storage_settings"`
		} `json:"tariff"`
	}
	if err := c.envoyGetOptional(ctx, pathTariff, &out); err != nil {
		return nil, err
	}
	if out.Tariff.StorageSettings == nil {
		return nil, fmt.Errorf("%s has no storage settings: %w", pathTariff, ErrUnsupportedFirmware)
	}
	return out.Tariff.StorageSettings, nil
}

// Grid connection states.
const (
	GridTied    = "grid-tied"
	Islanded    = "islanded"
	GridUnknown = "unknown"
)

// GridStatus summarizes whether the site is connected to the grid.
type GridStatus struct {
	State  string `json:"state"`
	Source string `json:"source"` // which endpoint decided it
}

// DeriveGridStatus decides grid-tied or islanded from the relay (preferred) or
// the live-data main relay state. Either argument may be nil.
func DeriveGridStatus(relay *EnsembleRelay, live *LiveDataStatus) GridStatus {
	if relay != nil {
		switch relay.MainsOperState {
		case "closed":
			return GridStatus{GridTied, pathEnsembleRelay}
		case "open":
			return GridStatus{Islanded, pathEnsembleRelay}
		}
	}
	if live != nil && live.Meters.MainRelayState != nil {
		if *live.Meters.MainRelayState == 1 {
			return GridStatus{GridTied, pathLiveDataStatus}
		}
		return GridStatus{Islanded, pathLiveDataStatus}
	}
	return GridStatus{State: GridUnknown}
}
