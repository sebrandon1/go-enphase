package mockcloud_test

import (
	"net/http"
	"testing"

	"github.com/sebrandon1/go-enphase/lib"
	"github.com/sebrandon1/go-enphase/lib/mockcloud"
)

func newClient(t *testing.T) *lib.Client {
	t.Helper()
	srv := mockcloud.NewServer()
	orig := lib.CloudBaseURL
	lib.CloudBaseURL = srv.URL
	t.Cleanup(func() {
		lib.CloudBaseURL = orig
		srv.Close()
	})
	c, err := lib.NewClient("key", "token")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestEveryEndpointDecodesIntoLibStructs(t *testing.T) {
	c := newClient(t)
	id := mockcloud.SystemID

	if systems, err := c.ListSystems(); err != nil || len(systems) != 1 {
		t.Errorf("ListSystems: %v, %v", systems, err)
	}
	if sys, err := c.GetSystem(id); err != nil || sys.Name == "" {
		t.Errorf("GetSystem: %v, %v", sys, err)
	}
	if sum, err := c.GetSystemSummary(id); err != nil || sum.SizeW == 0 {
		t.Errorf("GetSystemSummary: %v, %v", sum, err)
	}
	if devs, err := c.ListDevices(id); err != nil || len(devs) != 3 {
		t.Errorf("ListDevices: %d, %v", len(devs), err)
	}
	if _, err := c.GetProductionMeterReadings(id); err != nil {
		t.Errorf("GetProductionMeterReadings: %v", err)
	}
	if e, err := c.GetEnergyLifetime(id, "2023-11-01", "2023-11-07"); err != nil || len(e.Production) != 7 {
		t.Errorf("GetEnergyLifetime: %v, %v", e, err)
	}
	if e, err := c.GetConsumptionLifetime(id, "2023-11-01", "2023-11-07"); err != nil || len(e.Consumption) != 7 {
		t.Errorf("GetConsumptionLifetime: %v, %v", e, err)
	}
	if e, err := c.GetEnergyImportLifetime(id, "2023-11-01", "2023-11-07"); err != nil || len(e.Import) != 7 || e.Import[0] != 4500 {
		t.Errorf("GetEnergyImportLifetime: %+v, %v", e, err)
	}
	if e, err := c.GetEnergyExportLifetime(id, "2023-11-01", "2023-11-07"); err != nil || len(e.Export) != 7 || e.Export[6] != 800 {
		t.Errorf("GetEnergyExportLifetime: %+v, %v", e, err)
	}
	if lt, err := c.GetLatestTelemetry(id); err != nil || len(lt.Devices["meters"]) != 2 {
		t.Errorf("GetLatestTelemetry: %v, %v", lt, err)
	}
	if _, err := c.GetBatteryStatus(id); err != nil {
		t.Errorf("GetBatteryStatus: %v", err)
	}
}

func TestUnknownSystemIs404(t *testing.T) {
	c := newClient(t)
	if _, err := c.GetSystem("999"); err == nil {
		t.Error("expected error for unknown system")
	}
}

func TestMissingCredentialsAre401(t *testing.T) {
	srv := mockcloud.NewServer()
	defer srv.Close()
	for _, hdr := range []http.Header{
		{},
		{"Authorization": {"Bearer t"}},
		{"Key": {"k"}},
	} {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v4/systems", nil)
		req.Header = hdr
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("headers %v: status %d, want 401", hdr, resp.StatusCode)
		}
	}
}

func TestAlertEndpoints(t *testing.T) {
	srv := mockcloud.NewServer()
	defer srv.Close()
	orig := lib.CloudBaseURL
	lib.CloudBaseURL = srv.URL
	defer func() { lib.CloudBaseURL = orig }()
	c, err := lib.NewClient("key", "token")
	if err != nil {
		t.Fatal(err)
	}
	if a, err := c.ListOpenAlarms(mockcloud.SystemID); err != nil || len(a) != 1 || a[0].Severity != 3 {
		t.Errorf("ListOpenAlarms: %+v, %v", a, err)
	}
	if e, err := c.ListOpenEvents(mockcloud.SystemID); err != nil || len(e) != 1 || e[0].Status != "Open" {
		t.Errorf("ListOpenEvents: %+v, %v", e, err)
	}
	if ty, err := c.ListEventTypes(); err != nil || len(ty) != 1 || ty[0].RecommendedAction == "" {
		t.Errorf("ListEventTypes: %+v, %v", ty, err)
	}
}
