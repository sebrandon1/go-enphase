package cmd

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/sebrandon1/go-enphase/lib"
	"github.com/spf13/cobra"
)

const (
	loginTimeout     = 5 * time.Minute
	defaultLoginPath = "/callback"
)

var loginRedirectURI string

var authLoginCmd = &cobra.Command{
	Use:   cmdLogin,
	Short: "Authorize with Enlighten in a browser and save the tokens",
	Long: `Print an authorization URL, receive the callback on a loopback listener,
exchange the code for tokens and save them to the config file.

The redirect URI must be registered on your Enphase developer application. With
no --redirect-uri a random loopback port is used, which only works if your app
allows it; otherwise register http://127.0.0.1:<port>/callback and pass it here.
A non-loopback redirect URI switches to manual mode: open the URL, then paste
the code value from the redirected address.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if clientID == "" || clientSecret == "" {
			return fmt.Errorf("--client-id and --client-secret (or ENPHASE_CLIENT_ID / ENPHASE_CLIENT_SECRET) are required")
		}
		key := apiKey
		if key == "" {
			key = "unused" // the token endpoint authenticates with the client credentials
		}
		client, err := lib.NewClientWithRefresh(key, "login", "", clientID, clientSecret)
		if err != nil {
			return err
		}
		redirect := loginRedirectURI
		if redirect == "" && loadedConfig != nil {
			redirect = loadedConfig.RedirectURI
		}
		ctx, cancel := context.WithTimeout(context.Background(), loginTimeout)
		defer cancel()
		return runLogin(ctx, loginDeps{
			clientID: clientID, redirect: redirect, in: os.Stdin, out: os.Stdout,
			exchange: func(ctx context.Context, code, redirectURI string) (*lib.TokenInfo, error) {
				return client.ExchangeAuthCodeCtx(ctx, code, redirectURI)
			},
			save: saveLoginTokens,
		})
	},
}

type loginDeps struct {
	clientID, redirect string
	in                 io.Reader
	out                io.Writer
	exchange           func(ctx context.Context, code, redirectURI string) (*lib.TokenInfo, error)
	save               func(accessToken, refreshToken string) error
}

// runLogin drives the OAuth authorization-code flow.
func runLogin(ctx context.Context, d loginDeps) error {
	state, err := lib.NewOAuthState()
	if err != nil {
		return fmt.Errorf("error generating state: %w", err)
	}
	addr, path, loopback := loopbackTarget(d.redirect)

	var code, redirectURI string
	if loopback {
		cs, err := lib.NewCallbackServer(addr, path, state)
		if err != nil {
			return err
		}
		defer cs.Close()
		redirectURI = cs.RedirectURI
		if d.redirect != "" {
			redirectURI = d.redirect
		}
		fmt.Fprintf(d.out, "Open this URL in your browser and approve access:\n\n  %s\n\nWaiting for the callback on %s ...\n",
			lib.AuthorizeURL(d.clientID, redirectURI, state), cs.RedirectURI)
		if code, err = cs.Wait(ctx); err != nil {
			return fmt.Errorf("authorization failed: %w", err)
		}
	} else {
		redirectURI = d.redirect
		fmt.Fprintf(d.out, "Open this URL, approve access, then paste the code value from the redirected address:\n\n  %s\n\nCode: ",
			lib.AuthorizeURL(d.clientID, redirectURI, state))
		line, err := bufio.NewReader(d.in).ReadString('\n')
		if err != nil && line == "" {
			return fmt.Errorf("error reading code: %w", err)
		}
		code = strings.TrimSpace(line)
	}

	token, err := d.exchange(ctx, code, redirectURI)
	if err != nil {
		return fmt.Errorf("error exchanging code: %w", err)
	}
	if err := d.save(token.AccessToken, token.RefreshToken); err != nil {
		return fmt.Errorf("error saving tokens: %w", err)
	}
	fmt.Fprintln(d.out, "Logged in. Tokens saved.")
	return nil
}

// loopbackTarget decides where to listen. An empty redirect means a random
// loopback port. Only http redirects to loopback hosts are served locally.
func loopbackTarget(redirect string) (addr, path string, ok bool) {
	if redirect == "" {
		return "127.0.0.1:0", defaultLoginPath, true
	}
	u, err := url.Parse(redirect)
	if err != nil || u.Scheme != "http" {
		return "", "", false
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return "", "", false
	}
	port := u.Port()
	if port == "" {
		port = "80"
	}
	p := u.Path
	if p == "" {
		p = "/"
	}
	return net.JoinHostPort(host, port), p, true
}

func saveLoginTokens(accessToken, refreshToken string) error {
	cfg := loadedConfig
	if cfg == nil {
		cfg = &lib.Config{Path: configFile}
	}
	return cfg.SaveTokens(accessToken, refreshToken)
}

func init() {
	authLoginCmd.Flags().StringVar(&loginRedirectURI, "redirect-uri", "", "Registered OAuth redirect URI (default: ENPHASE_REDIRECT_URI, else a random loopback port)")
	authCmd.AddCommand(authLoginCmd)
}
