package sahara

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

const (
	envAddress = "SAHARA_API"
	envToken   = "SAHARA_API_TOKEN"
)

// Placeholder, ends: what Go's own default transport gives an idle connection.
const idleConnTimeout = 90 * time.Second

// Derived, ends: a quarter of the default patience in whole seconds, so that a
// connection that is gone is found, and its calls sent again, within half of it.
const askAlive = defaultPatience / 4 / time.Second * time.Second

var errEmptyToken = fmt.Errorf("sahara: %w: the access token in ClientOptions.Token is empty", ErrNotSent)

// ClientOptions is what a client is made with.
type ClientOptions struct {
	// The install's address. SAHARA_API when empty.
	Address string
	// An access token. SAHARA_API_TOKEN when nil. An empty one is refused.
	Token *Secret
	// How long a call without a clear answer is sent again. 30 seconds when
	// zero. When negative, a call is sent once, and only its context ends it.
	Patience time.Duration
	// Believe only the authority that the token names (true), or also what the machine trusts (false).
	// SAHARA_TLS_PIN when nil. With neither, a client pins at an IP address and not at a name.
	TLSPin *bool
	// A PEM file of roots to believe besides the machine's. Not read when pinning. SAHARA_CA_BUNDLE when empty.
	CABundle string
	// Whom to believe in place of the token's authority and TLSPin.
	Trust *Trust
}

// Client calls one install. It is safe for concurrent use.
type Client struct {
	address   string
	host      string
	token     Secret
	patience  time.Duration
	settings  trustSettings
	trust     trust
	transport *http.Transport
	bulk      *http.Transport
	seen      *atomic.Int64
}

// NewClient makes a client and sends nothing.
func NewClient(options *ClientOptions) (*Client, error) {
	if options == nil {
		options = &ClientOptions{}
	}
	address := options.Address
	if address == "" {
		address = os.Getenv(envAddress)
	}
	if address == "" {
		return nil, errors.New("sahara: no address: set " + envAddress + " or ClientOptions.Address")
	}
	token := Secret(os.Getenv(envToken))
	if options.Token != nil {
		token = *options.Token
	} else if token == "" {
		return nil, errors.New("sahara: no access token: set " + envToken + " or ClientOptions.Token")
	}
	if token == "" {
		return nil, errEmptyToken
	}
	address, host, err := readAddress(address)
	if err != nil {
		return nil, err
	}
	settings, err := trustSettingsOf(options, token)
	if err != nil {
		return nil, fmt.Errorf("sahara: %w", err)
	}
	believed, err := settings.at(host)
	if err != nil {
		return nil, fmt.Errorf("sahara: %w", err)
	}
	patience := options.Patience
	if patience == 0 {
		patience = defaultPatience
	}
	return &Client{
		address:   address,
		host:      host,
		token:     token,
		patience:  patience,
		settings:  settings,
		trust:     believed,
		transport: newTransport(believed.config(host)),
		bulk:      newTransport(believed.config(host)),
		seen:      new(atomic.Int64),
	}, nil
}

// With makes a client of the same install that differs in the options that are set, and shares the
// connections where it can. It believes whom the first client believes, also at another address or with
// another token, unless Trust, TLSPin or CABundle is set. It does not read the environment.
func (c *Client) With(options *ClientOptions) (*Client, error) {
	if options == nil {
		options = &ClientOptions{}
	}
	other := *c
	if options.Token != nil {
		if *options.Token == "" {
			return nil, errEmptyToken
		}
		other.token = *options.Token
	}
	if options.Address != "" {
		address, host, err := readAddress(options.Address)
		if err != nil {
			return nil, err
		}
		other.address, other.host = address, host
	}
	if options.Patience != 0 {
		other.patience = options.Patience
	}
	if err := other.believe(options); err != nil {
		return nil, fmt.Errorf("sahara: %w", err)
	}
	if other.host == c.host && other.trust == c.trust {
		return &other, nil
	}
	other.transport = believing(c.transport, other.trust.config(other.host))
	other.bulk = believing(c.bulk, other.trust.config(other.host))
	return &other, nil
}

func (c *Client) believe(options *ClientOptions) error {
	if options.CABundle != "" {
		c.settings.bundle = options.CABundle
	}
	if err := c.settings.choose(options); err != nil {
		return err
	}
	var err error
	if options.Trust != nil || options.TLSPin != nil {
		c.trust, err = c.settings.at(c.host)
	} else if options.CABundle != "" {
		c.trust, err = c.trust.withBundle(options.CABundle)
	}
	return err
}

func believing(transport *http.Transport, trust *tls.Config) *http.Transport {
	other := transport.Clone()
	other.TLSClientConfig = trust
	return other
}

func newTransport(trust *tls.Config) *http.Transport {
	return &http.Transport{
		DialContext:         (&net.Dialer{Timeout: askAlive}).DialContext,
		TLSClientConfig:     trust,
		TLSHandshakeTimeout: askAlive,
		ForceAttemptHTTP2:   true,
		HTTP2:               &http.HTTP2Config{SendPingTimeout: askAlive, PingTimeout: askAlive},
		IdleConnTimeout:     idleConnTimeout,
	}
}

// Address is the install's address.
func (c *Client) Address() string { return c.address }

// Patience is how long a call without a clear answer is sent again. It is negative when a call is sent once.
func (c *Client) Patience() time.Duration { return c.patience }

func readAddress(address string) (base, host string, err error) {
	parsed, err := url.Parse(address)
	if err != nil {
		return "", "", fmt.Errorf("sahara: the address cannot be read: %w", err)
	}
	if parsed.Scheme != "https" || parsed.Hostname() == "" {
		return "", "", fmt.Errorf("sahara: the address %q does not begin with https:// and a host", parsed.Redacted())
	}
	return strings.TrimRight(address, "/"), parsed.Hostname(), nil
}

// Format prints the install's address and nothing secret.
func (c *Client) Format(state fmt.State, _ rune) {
	fmt.Fprintf(state, "sahara.Client(%s)", c.address)
}
