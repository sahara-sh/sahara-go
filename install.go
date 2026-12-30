package sahara

import "context"

// Install reads the state of the install.
func (c *Client) Install(ctx context.Context) (*Install, error) {
	return send(ctx, c, installCall(), nil)
}

// HandOff has the leader step down for the named server. A hand-off to the leader changes nothing.
func (c *Client) HandOff(ctx context.Context, server string) (*Recorded, error) {
	return send(ctx, c, handOffCall(handOff{To: server}), nil)
}

// RevokeToken revokes an access token by its name, for good.
func (c *Client) RevokeToken(ctx context.Context, name string) (*Recorded, error) {
	return send(ctx, c, revokeTokenCall(name), nil)
}

// RevokedTokens reads the names of the access tokens that are revoked.
func (c *Client) RevokedTokens(ctx context.Context) (*RevokedTokens, error) {
	return send(ctx, c, revokedTokensCall(), nil)
}

// CreateJoinToken makes a token that lets a machine become a host of the install.
func (c *Client) CreateJoinToken(ctx context.Context, options *JoinTokenOptions) (*JoinToken, error) {
	if options == nil {
		options = &JoinTokenOptions{}
	}
	return send(ctx, c, joinTokenCall(*options), nil)
}
