package cmd

import (
	"fmt"
	"log/slog"
	"os"

	"github.com/sebrandon1/go-enphase/lib"
	"github.com/sebrandon1/go-toolbox/cobrautil"
	"github.com/sebrandon1/go-toolbox/confkit"
	"github.com/spf13/cobra"
)

// Version is set at build time via ldflags.
var Version = "dev"

var (
	apiKey       string
	accessToken  string
	refreshToken string
	clientID     string
	clientSecret string
	systemID     string
	envoyIP      string
	envoyToken   string
	envoySerial  string
	configFile   string

	configRatePerKWh    string
	configTimezone      string
	loadedConfig        *lib.Config
	configLoadAttempted bool

	verbose     bool
	dryRun      bool
	noCache     bool
	ignoreQuota bool
	dryRunRec   *lib.DryRun

	cloudClient *lib.Client
	localClient *lib.Client
)

var rootCmd = &cobra.Command{
	Use:           "go-enphase",
	Short:         "Enphase CLI interacts with the Enphase cloud API and local Envoy gateway",
	SilenceErrors: true,
	SilenceUsage:  true,
	PersistentPreRun: func(cmd *cobra.Command, args []string) {
		loadConfigIfAvailable()
		startDryRun()
	},
}

var getCmd = &cobra.Command{
	Use:   cmdGet,
	Short: "Get data from Enphase cloud API",
}

var authCmd = &cobra.Command{
	Use:   cmdAuth,
	Short: "Authentication management",
}

var envoyCmd = &cobra.Command{
	Use:   cmdEnvoy,
	Short: "Local Envoy gateway commands",
}

func init() {
	cobrautil.SetVersion(rootCmd, Version)

	rootCmd.PersistentFlags().StringVar(&apiKey, "api-key", "", "Enphase API key")
	rootCmd.PersistentFlags().StringVar(&accessToken, "access-token", "", "OAuth2 access token")
	rootCmd.PersistentFlags().StringVar(&refreshToken, "refresh-token", "", "OAuth2 refresh token")
	rootCmd.PersistentFlags().StringVar(&clientID, "client-id", "", "OAuth2 client ID")
	rootCmd.PersistentFlags().StringVar(&clientSecret, "client-secret", "", "OAuth2 client secret")
	rootCmd.PersistentFlags().StringVar(&systemID, "system-id", "", "Enphase system ID")
	rootCmd.PersistentFlags().StringVar(&envoyIP, "envoy-ip", "", "Local Envoy gateway IP address")
	rootCmd.PersistentFlags().StringVar(&envoyToken, "envoy-token", "", "Local Envoy JWT token")
	rootCmd.PersistentFlags().StringVar(&envoySerial, "envoy-serial", "", "Envoy serial number")
	rootCmd.PersistentFlags().StringVar(&configFile, "config", "", "Config file path (default: ~/.enphase/config)")
	rootCmd.PersistentFlags().StringVarP(&outputFormat, "output", "o", "text", "Output format: text or json")
	rootCmd.PersistentFlags().StringVar(&storePathFlag, "db", "", "Local store path (default: data.db next to the config file)")
	rootCmd.PersistentFlags().BoolVar(&verbose, "verbose", false, "Log HTTP requests to stderr")
	rootCmd.PersistentFlags().BoolVar(&dryRun, "dry-run", false, "Print the cloud API calls a command would make, without making them")
	rootCmd.PersistentFlags().BoolVar(&noCache, "no-cache", false, "Bypass the on-disk response cache")
	rootCmd.PersistentFlags().BoolVar(&ignoreQuota, "ignore-quota", false, "Keep calling the cloud API after the monthly quota is used up")

	rootCmd.AddCommand(getCmd)
	rootCmd.AddCommand(authCmd)
	rootCmd.AddCommand(envoyCmd)
	rootCmd.AddCommand(cobrautil.NewCompletionCommand(rootCmd, rootCmd.Name()))
	rootCmd.AddCommand(&cobra.Command{
		Use:   "version",
		Short: "Print the version number",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Println("go-enphase version", Version)
		},
	})
}

func requireSystemID() error {
	if systemID != "" {
		return nil
	}
	if fromStore {
		return systemIDFromStore()
	}

	client, err := getCloudClient()
	if err != nil {
		return err
	}
	systems, err := client.ListSystems()
	if err != nil {
		return fmt.Errorf("--system-id not provided and failed to list systems: %w", err)
	}
	if len(systems) == 0 {
		return fmt.Errorf("--system-id not provided and no systems found in account")
	}

	systemID = fmt.Sprintf("%d", systems[0].SystemID)
	return nil
}

func getCloudClient() (*lib.Client, error) {
	if cloudClient != nil {
		return cloudClient, nil
	}
	client, err := lib.NewClientWithRefresh(apiKey, accessToken, refreshToken, clientID, clientSecret)
	if err != nil {
		return nil, fmt.Errorf("error creating client: %w", err)
	}
	client.OnTokenRefresh = func(at, rt string) {
		accessToken = at
		refreshToken = rt
		if loadedConfig != nil {
			_ = loadedConfig.SaveTokens(at, rt)
		}
	}
	if verbose {
		lib.WithLogger(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug})))(client)
	}
	applyCloudOptions(client)
	cloudClient = client
	return client, nil
}

func getEnvoyClient() (*lib.Client, error) {
	if localClient != nil {
		return localClient, nil
	}
	client, err := lib.NewEnvoyClient(envoyIP, envoyToken)
	if err != nil {
		return nil, fmt.Errorf("error creating envoy client: %w", err)
	}
	if verbose {
		lib.WithLogger(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug})))(client)
	}
	localClient = client
	return client, nil
}

// loadConfigIfAvailable loads config from file then falls back to environment
// variables. CLI flags always take precedence; config file beats env vars.
func loadConfigIfAvailable() {
	if configLoadAttempted {
		return
	}
	configLoadAttempted = true

	cfg, err := lib.LoadConfig(configFile)
	if err == nil {
		loadedConfig = cfg
		applyConfigFile(cfg)
	}

	// Env vars fill in anything the config file left empty.
	applyEnvFallbacks()
}

func applyConfigFile(cfg *lib.Config) {
	if apiKey == "" {
		apiKey = cfg.APIKey
	}
	if accessToken == "" {
		accessToken = cfg.AccessToken
	}
	if refreshToken == "" {
		refreshToken = cfg.RefreshToken
	}
	if clientID == "" {
		clientID = cfg.ClientID
	}
	if clientSecret == "" {
		clientSecret = cfg.ClientSecret
	}
	if systemID == "" {
		systemID = cfg.SystemID
	}
	if envoyIP == "" {
		envoyIP = cfg.EnvoyIP
	}
	if envoyToken == "" {
		envoyToken = cfg.EnvoyToken
	}
	if envoySerial == "" {
		envoySerial = cfg.EnvoySerial
	}
	if configRatePerKWh == "" {
		configRatePerKWh = cfg.RatePerKWh
	}
	if configTimezone == "" {
		configTimezone = cfg.Timezone
	}
}

// applyEnvFallbacks fills in any configuration variables still unset after
// CLI flags and config file have been applied.
func applyEnvFallbacks() {
	if apiKey == "" {
		apiKey = confkit.EnvString("ENPHASE_API_KEY", "")
	}
	if accessToken == "" {
		accessToken = confkit.EnvString("ENPHASE_ACCESS_TOKEN", "")
	}
	if refreshToken == "" {
		refreshToken = confkit.EnvString("ENPHASE_REFRESH_TOKEN", "")
	}
	if clientID == "" {
		clientID = confkit.EnvString("ENPHASE_CLIENT_ID", "")
	}
	if clientSecret == "" {
		clientSecret = confkit.EnvString("ENPHASE_CLIENT_SECRET", "")
	}
	if systemID == "" {
		systemID = confkit.EnvString("ENPHASE_SYSTEM_ID", "")
	}
	if envoyIP == "" {
		envoyIP = confkit.EnvString("ENPHASE_ENVOY_IP", "")
	}
	if envoyToken == "" {
		envoyToken = confkit.EnvString("ENPHASE_ENVOY_TOKEN", "")
	}
	if envoySerial == "" {
		envoySerial = confkit.EnvString("ENPHASE_ENVOY_SERIAL", "")
	}
	if configRatePerKWh == "" {
		configRatePerKWh = confkit.EnvString("ENPHASE_RATE_PER_KWH", "")
	}
	if configTimezone == "" {
		configTimezone = confkit.EnvString("ENPHASE_TIMEZONE", "")
	}
}

// Execute executes the root command.
func Execute() error {
	err := cobrautil.Execute(rootCmd)
	return finishDryRun(os.Stderr, err)
}
