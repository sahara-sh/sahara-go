package sahara

import (
	"context"
	"net/url"
)

// Mount mounts a bucket or a named mount. The same mount again changes nothing.
func (s *Sandbox) Mount(ctx context.Context, request MountRequest) (*Mounted, error) {
	return send(ctx, s.client, mountCall(s.id, request), nil)
}

// Mounts reads every mount that the sandbox has.
func (s *Sandbox) Mounts(ctx context.Context) (*MountList, error) {
	return send(ctx, s.client, listMountsCall(s.id), nil)
}

// Unmount removes the mount at a path, and says if one was there.
func (s *Sandbox) Unmount(ctx context.Context, path string) (*Unmounted, error) {
	return send(ctx, s.client, unmountCall(s.id), url.Values{"path": {path}})
}

// NamedMounts reads the names of the access token's named mounts.
func (c *Client) NamedMounts(ctx context.Context) ([]string, error) {
	list, err := send(ctx, c, namedMountsCall(), nil)
	if err != nil {
		return nil, err
	}
	return list.Names, nil
}

// DeleteNamedMount deletes every file of a named mount.
func (c *Client) DeleteNamedMount(ctx context.Context, name string) (*NamedMountDeleted, error) {
	return send(ctx, c, deleteNamedMountCall(name), nil)
}
