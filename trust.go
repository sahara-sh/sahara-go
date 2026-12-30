package sahara

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"strings"
)

const (
	envPin    = "SAHARA_TLS_PIN"
	envBundle = "SAHARA_CA_BUNDLE"
)

const installServerName = "server.sahara.internal"

const (
	pinnedHint   = "The client believes only the install's own authority that the access token names, as it does at an IP address and with SAHARA_TLS_PIN=1 (or --tls-pin): check that the token is this install's."
	besideHint   = "The client believes what this machine trusts for the name it dialed, the roots of the bundle SAHARA_CA_BUNDLE names, and the install's own authority that the access token names: check that the token is this install's, or add the gateway's root with SAHARA_CA_BUNDLE."
	machineHint  = "The client believes what this machine trusts for the name it dialed and the roots of the bundle SAHARA_CA_BUNDLE names; the access token names no authority of the install's, so the install's own certificate is not believed: use a token that names it, or add the gateway's root with SAHARA_CA_BUNDLE."
	unpinnedHint = " SAHARA_TLS_PIN=0 (or a pin set to false) turned off the pin an IP address has."
)

// Trust is whom a client believes, whatever its token names.
type Trust struct {
	// The SHA-256 of the certificate of the install's own authority, in hex. Empty names none.
	Authority string
	// Also believe what this machine trusts, and the CA bundle.
	Machine bool
}

type fingerprint [sha256.Size]byte

type trustSettings struct {
	token  Secret
	pin    *bool
	bundle string
	given  *Trust
}

type trust struct {
	authority *fingerprint
	machine   bool
	roots     *x509.CertPool
	unpinned  bool
}

type untrustedError struct {
	hint string
	err  error
}

func (e *untrustedError) Error() string {
	return fmt.Sprintf("the gateway's certificate is not one the client believes: %v. %s", e.err, e.hint)
}

func (e *untrustedError) Unwrap() error { return e.err }

func trustSettingsOf(options *ClientOptions, token Secret) (trustSettings, error) {
	settings := trustSettings{token: token, bundle: options.CABundle}
	if settings.bundle == "" {
		settings.bundle = os.Getenv(envBundle)
	}
	if err := settings.choose(options); err != nil {
		return trustSettings{}, err
	}
	if settings.given != nil || settings.pin != nil {
		return settings, nil
	}
	pin, err := pinInEnvironment()
	settings.pin = pin
	return settings, err
}

func (s *trustSettings) choose(options *ClientOptions) error {
	switch {
	case options.Trust != nil && options.TLSPin != nil:
		return errors.New("ClientOptions.Trust and ClientOptions.TLSPin both say whom to believe: set one of them")
	case options.Trust != nil:
		s.given, s.pin = new(*options.Trust), nil
	case options.TLSPin != nil:
		s.given, s.pin = nil, new(*options.TLSPin)
	}
	return nil
}

func pinInEnvironment() (*bool, error) {
	said := os.Getenv(envPin)
	switch strings.ToLower(strings.TrimSpace(said)) {
	case "":
		return nil, nil
	case "1", "true":
		return new(true), nil
	case "0", "false":
		return new(false), nil
	}
	return nil, fmt.Errorf("%s is %q: say 1 (or true) to pin the install's authority, or 0 (or false)", envPin, said)
}

func (s trustSettings) at(host string) (trust, error) {
	believed, err := s.choiceAt(host)
	if err != nil {
		return believed, err
	}
	return believed.withBundle(s.bundle)
}

func (t trust) withBundle(bundle string) (trust, error) {
	if !t.machine || bundle == "" {
		return t, nil
	}
	roots, err := machineRootsAnd(bundle)
	t.roots = roots
	return t, err
}

func (s trustSettings) choiceAt(host string) (trust, error) {
	if s.given != nil {
		return trustGiven(*s.given)
	}
	authority, err := authorityIn(s.token)
	_, notIP := netip.ParseAddr(host)
	dialsIP := notIP == nil
	switch {
	case s.pin != nil && *s.pin:
		if err == nil && authority == nil {
			err = errors.New("pinning believes the install's authority that the access token names, and this token names none (it was made with --no-ca): make one that does, or do not pin")
		}
		return trust{authority: authority}, err
	case s.pin == nil && dialsIP && (err != nil || authority != nil):
		return trust{authority: authority}, err
	}
	return trust{authority: authority, machine: true, unpinned: s.pin != nil && dialsIP}, nil
}

func trustGiven(given Trust) (trust, error) {
	if given.Authority == "" {
		if !given.Machine {
			return trust{}, errors.New("ClientOptions.Trust believes nobody: set its Authority or its Machine")
		}
		return trust{machine: true}, nil
	}
	authority, err := fingerprintIn(given.Authority)
	if err != nil {
		return trust{}, fmt.Errorf("ClientOptions.Trust names an authority by %w", err)
	}
	return trust{authority: authority, machine: given.Machine}, nil
}

func machineRootsAnd(bundle string) (*x509.CertPool, error) {
	data, err := os.ReadFile(bundle)
	if err != nil {
		return nil, fmt.Errorf("the CA bundle cannot be read: %w", err)
	}
	added, err := certificatesIn(data)
	if err != nil {
		return nil, fmt.Errorf("the CA bundle %s: %w", bundle, err)
	}
	roots, err := x509.SystemCertPool()
	if err != nil {
		return nil, fmt.Errorf("the roots that this machine trusts cannot be read: %w", err)
	}
	for _, certificate := range added {
		roots.AddCert(certificate)
	}
	return roots, nil
}

func (t trust) config(host string) *tls.Config {
	if t.authority == nil {
		return &tls.Config{RootCAs: t.roots}
	}
	config := &tls.Config{
		InsecureSkipVerify: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			if err := t.verify(state, host); err != nil {
				return &tls.CertificateVerificationError{UnverifiedCertificates: state.PeerCertificates, Err: err}
			}
			return nil
		},
	}
	if !t.machine {
		config.MinVersion = tls.VersionTLS13
		config.ServerName = installServerName
	}
	return config
}

func (t trust) verify(state tls.ConnectionState, host string) error {
	shown := state.PeerCertificates
	for _, certificate := range shown {
		if sha256.Sum256(certificate.Raw) != *t.authority {
			continue
		}
		if state.Version < tls.VersionTLS13 {
			return errors.New("the gateway showed the install's own authority over a TLS older than 1.3")
		}
		alone := x509.NewCertPool()
		alone.AddCert(certificate)
		return verifyChain(shown, alone, installServerName)
	}
	if !t.machine {
		return errors.New("the gateway showed no certificate of the authority that the access token names")
	}
	return verifyChain(shown, t.roots, host)
}

func verifyChain(shown []*x509.Certificate, roots *x509.CertPool, name string) error {
	intermediates := x509.NewCertPool()
	for _, certificate := range shown[1:] {
		intermediates.AddCert(certificate)
	}
	_, err := shown[0].Verify(x509.VerifyOptions{DNSName: name, Roots: roots, Intermediates: intermediates})
	return err
}

func (t trust) explain(err error) error {
	refusal, refused := errors.AsType[*tls.CertificateVerificationError](err)
	if !refused {
		return err
	}
	return &untrustedError{hint: t.hint(), err: refusal}
}

func (t trust) hint() string {
	hint := besideHint
	switch {
	case !t.machine:
		hint = pinnedHint
	case t.authority == nil:
		hint = machineHint
	}
	if t.unpinned {
		hint += unpinnedHint
	}
	return hint
}

func certificatesIn(data []byte) ([]*x509.Certificate, error) {
	const begin = "-----BEGIN CERTIFICATE-----"
	var certificates []*x509.Certificate
	for block, rest := pem.Decode(data); block != nil; block, rest = pem.Decode(rest) {
		if block.Type != "CERTIFICATE" {
			continue
		}
		certificate, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("a certificate cannot be read: %w", err)
		}
		certificates = append(certificates, certificate)
	}
	if bytes.Count(data, []byte(begin)) != len(certificates) {
		return nil, errors.New("a certificate cannot be read: its PEM is not whole")
	}
	if len(certificates) == 0 {
		return nil, errors.New("the PEM holds no certificate (" + begin + ")")
	}
	return certificates, nil
}

func authorityIn(token Secret) (*fingerprint, error) {
	parts := strings.Split(string(token), ".")
	if len(parts) != 3 || parts[0] != "sat1" {
		return nil, errors.New("the access token cannot be read: it is not sat1, claims and a signature with dots between")
	}
	data, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return nil, errors.New("the access token cannot be read: its claims are not base64")
	}
	var claims *struct {
		CA *string `json:"ca"`
	}
	if json.Unmarshal(data, &claims) != nil || claims == nil {
		return nil, errors.New("the access token cannot be read: its claims are not JSON of the expected form")
	}
	if claims.CA == nil {
		return nil, nil
	}
	authority, err := fingerprintIn(*claims.CA)
	if err != nil {
		return nil, fmt.Errorf("the access token names its install's authority by %w", err)
	}
	return authority, nil
}

func fingerprintIn(text string) (*fingerprint, error) {
	named, err := hex.DecodeString(text)
	if err != nil || len(named) != sha256.Size {
		return nil, errors.New("something that is not a SHA-256 fingerprint")
	}
	return (*fingerprint)(named), nil
}
