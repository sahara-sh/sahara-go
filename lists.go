package sahara

import (
	"context"
	"encoding/json"
	"iter"
	"maps"
	"net/url"
	"slices"
	"strconv"
)

// SandboxesOptions is which sandboxes a list gives.
type SandboxesOptions struct {
	// The labels that a sandbox has to carry, each with this value.
	Labels map[string]string
	// The phase that a sandbox has to be in.
	Phase Phase
	// The least journal position that the answers are as of.
	MinPosition int64
	// Whether each sandbox has what an operator reads of it too.
	Explain bool
	// The most sandboxes in all. Zero is no limit.
	Limit int
}

// Sandboxes lists the sandboxes. It reads each page when the loop needs it.
func (c *Client) Sandboxes(ctx context.Context, options *SandboxesOptions) iter.Seq2[SandboxInfo, error] {
	if options == nil {
		options = &SandboxesOptions{}
	}
	if err := checkNumbers(options); err != nil {
		return failing[SandboxInfo](err)
	}
	query := selecting(options.Labels, options.MinPosition)
	if options.Phase != "" {
		query.Set("phase", string(options.Phase))
	}
	if options.Explain {
		query.Set("explain", "true")
	}
	return pages(options.Limit, func(cursor string) ([]SandboxInfo, string, error) {
		page, err := send(ctx, c, listSandboxesCall(), pageAt(query, cursor))
		if err != nil {
			return nil, "", err
		}
		return page.Sandboxes, page.Cursor, nil
	})
}

// SnapshotsOptions is which snapshots a list gives.
type SnapshotsOptions struct {
	// The labels that a snapshot has to carry, each with this value.
	Labels map[string]string
	// The least journal position that the answers are as of.
	MinPosition int64
	// The most snapshots in all. Zero is no limit.
	Limit int
}

// Snapshots lists the snapshots. It reads each page when the loop needs it.
func (c *Client) Snapshots(ctx context.Context, options *SnapshotsOptions) iter.Seq2[SnapshotInfo, error] {
	if options == nil {
		options = &SnapshotsOptions{}
	}
	if err := checkNumbers(options); err != nil {
		return failing[SnapshotInfo](err)
	}
	query := selecting(options.Labels, options.MinPosition)
	return pages(options.Limit, func(cursor string) ([]SnapshotInfo, string, error) {
		page, err := send(ctx, c, listSnapshotsCall(), pageAt(query, cursor))
		if err != nil {
			return nil, "", err
		}
		return page.Snapshots, page.Cursor, nil
	})
}

func selecting(labels map[string]string, minPosition int64) url.Values {
	query := url.Values{}
	if len(labels) > 0 {
		query.Set("labels", labelPairs(labels))
	}
	if minPosition != 0 {
		query.Set("min_position", strconv.FormatInt(minPosition, 10))
	}
	return query
}

func labelPairs(labels map[string]string) string {
	pairs := make([][2]string, 0, len(labels))
	for _, key := range slices.Sorted(maps.Keys(labels)) {
		pairs = append(pairs, [2]string{key, labels[key]})
	}
	text, err := json.Marshal(pairs)
	if err != nil {
		panic(err)
	}
	return string(text)
}

func pageAt(query url.Values, cursor string) url.Values {
	if cursor == "" {
		return query
	}
	page := maps.Clone(query)
	page.Set("cursor", cursor)
	return page
}
