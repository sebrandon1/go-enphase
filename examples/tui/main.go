package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/sebrandon1/go-enphase/lib"
	"github.com/sebrandon1/go-enphase/lib/mockenvoy"
)

func main() {
	if err := run(os.Args[1:], os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, errOut *os.File) error {
	fs := flag.NewFlagSet("tui", flag.ContinueOnError)
	fs.SetOutput(errOut)
	configPath := fs.String("config", "", "config file (default ~/.enphase/config)")
	envoyIP := fs.String("envoy-ip", "", "Envoy IP address (default: ENPHASE_ENVOY_IP or the config file)")
	envoyToken := fs.String("envoy-token", "", "Envoy JWT (default: ENPHASE_ENVOY_TOKEN or the config file)")
	demo := fs.Bool("demo", false, "run against a built-in fake Envoy instead of real hardware")
	ascii := fs.Bool("ascii", false, "plain ASCII with no color (also set by NO_COLOR or TERM=dumb)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	activeTheme = chooseTheme(*ascii, os.Getenv)

	client, host, cleanup, err := buildClient(*demo, *configPath, *envoyIP, *envoyToken)
	if err != nil {
		return err
	}
	defer cleanup()

	m := NewModel(client, host, time.Now())
	defer m.Close()
	_, err = tea.NewProgram(m, tea.WithAltScreen()).Run()
	return err
}

// chooseTheme picks glyphs and color from flags and the environment.
func chooseTheme(ascii bool, getenv func(string) string) Theme {
	if ascii || getenv("NO_COLOR") != "" || getenv("TERM") == "dumb" {
		return PlainTheme
	}
	return Theme{Color: lipgloss.ColorProfile() != 0, Unicode: true}
}

// buildClient resolves connection settings: flags, then environment, then config file.
func buildClient(demo bool, configPath, ip, token string) (*lib.Client, string, func(), error) {
	if demo {
		srv, err := mockenvoy.Listen(mockenvoy.WithStreamInterval(time.Second))
		if err != nil {
			return nil, "", nil, fmt.Errorf("starting demo Envoy: %w", err)
		}
		c := &lib.Client{EnvoyIP: srv.Host(), EnvoyToken: mockenvoy.ThrowawayJWT(), HTTPClient: srv.HTTPClient()}
		return c, "demo (fake Envoy)", srv.Close, nil
	}
	ip, token = resolve(ip, "ENPHASE_ENVOY_IP", "ENVOY_IP"), resolve(token, "ENPHASE_ENVOY_TOKEN", "ENVOY_TOKEN")
	if ip == "" || token == "" {
		if cfg, err := lib.LoadConfig(configPath); err == nil {
			ip, token = first(ip, cfg.EnvoyIP), first(token, cfg.EnvoyToken)
		} else if configPath != "" {
			return nil, "", nil, fmt.Errorf("loading config: %w", err)
		}
	}
	if ip == "" {
		return nil, "", nil, fmt.Errorf("no Envoy IP: pass --envoy-ip, set ENPHASE_ENVOY_IP, or use --demo")
	}
	c, err := lib.NewEnvoyClient(ip, token)
	if err != nil {
		return nil, "", nil, fmt.Errorf("creating Envoy client: %w", err)
	}
	return c, ip, func() {}, nil
}

// resolve returns v, or the first non-empty environment variable.
func resolve(v string, envNames ...string) string {
	if v != "" {
		return v
	}
	for _, n := range envNames {
		if e := strings.TrimSpace(os.Getenv(n)); e != "" {
			return e
		}
	}
	return ""
}

func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
