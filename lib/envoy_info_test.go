package lib

import (
	"context"
	"testing"
	"time"

	"github.com/sebrandon1/go-enphase/lib/mockenvoy"
)

const infoXML = `<?xml version='1.0' encoding='UTF-8'?>
<envoy_info><time>1700000000</time><device><sn>SN000000</sn><pn>800-00654-r08</pn><software>D8.2.4225</software><imeter>true</imeter></device></envoy_info>`

func TestParseEnvoyInfo(t *testing.T) {
	info, err := ParseEnvoyInfo([]byte(infoXML))
	if err != nil {
		t.Fatal(err)
	}
	want := EnvoyInfo{Serial: "SN000000", PartNumber: "800-00654-r08", Software: "D8.2.4225", Metered: true, Time: 1700000000}
	if *info != want {
		t.Errorf("got %+v, want %+v", *info, want)
	}
}

func TestParseEnvoyInfoErrors(t *testing.T) {
	for name, body := range map[string]string{
		"empty":     "",
		"not xml":   "{json}",
		"no serial": `<envoy_info><device><pn>x</pn></device></envoy_info>`,
	} {
		if _, err := ParseEnvoyInfo([]byte(body)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestGetEnvoyInfoAgainstMock(t *testing.T) {
	for fw, wantMetered := range map[mockenvoy.Firmware]bool{mockenvoy.Metered: true, mockenvoy.NonMetered: false, mockenvoy.NoMeters: false} {
		srv := mockenvoy.NewServer(mockenvoy.WithFirmware(fw))
		c := &Client{EnvoyIP: srv.Host(), HTTPClient: srv.HTTPClient()} // no token: /info is open
		info, err := c.GetEnvoyInfo()
		srv.Close()
		if err != nil {
			t.Fatalf("%s: %v", fw, err)
		}
		if info.Metered != wantMetered || info.Serial != "SN000000" || info.Address != c.EnvoyIP {
			t.Errorf("%s: unexpected info %+v", fw, info)
		}
	}
}

func TestGetEnvoyInfoNoIP(t *testing.T) {
	if _, err := (&Client{HTTPClient: newHTTPClientWithTLS(true)}).GetEnvoyInfo(); err == nil {
		t.Error("expected error without an Envoy IP")
	}
}

func TestEnvoyInfoNoRetryRejectsNonEnvoys(t *testing.T) {
	srv := mockenvoy.NewServer()
	defer srv.Close()
	c := &Client{EnvoyIP: srv.Host(), HTTPClient: srv.HTTPClient()}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := c.envoyInfoNoRetry(ctx); err != nil {
		t.Fatalf("mock envoy should answer: %v", err)
	}
	dead := &Client{EnvoyIP: "127.0.0.1:1", HTTPClient: newHTTPClientWithTLS(true)}
	if _, err := dead.envoyInfoNoRetry(ctx); err == nil {
		t.Error("expected connection error")
	}
}
