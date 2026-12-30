package sahara

import "context"

// OpenPort opens a port of the sandbox to the web, for whoever has the address in the answer.
// A port that is open already stays so, and other networks replace the ones it has.
func (s *Sandbox) OpenPort(ctx context.Context, port int, options *OpenPortOptions) (*OpenPort, error) {
	if err := checkNumber("port", int64(port)); err != nil {
		return nil, err
	}
	var limits OpenPortOptions
	if options != nil {
		limits = *options
	}
	return send(ctx, s.client, openPortCall(s.id, port, limits), nil)
}

// ClosePort closes a port of the sandbox to the web, and cuts off whoever is connected.
func (s *Sandbox) ClosePort(ctx context.Context, port int) (*Recorded, error) {
	if err := checkNumber("port", int64(port)); err != nil {
		return nil, err
	}
	return send(ctx, s.client, closePortCall(s.id, port), nil)
}

// SSH reads the keys for the sandbox's SSH server. An SSH client reaches it over a Dial to its port.
func (s *Sandbox) SSH(ctx context.Context) (*SSHInfo, error) {
	return send(ctx, s.client, sshCall(s.id), nil)
}
