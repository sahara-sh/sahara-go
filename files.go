package sahara

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"iter"
	"net/url"
	"strconv"
)

// ReadFileOptions is which part of a file is read.
type ReadFileOptions struct {
	// Where the part begins.
	Offset int64
	// The most bytes to read. Nil reads to the end.
	Length *int64
}

// ReadFile reads a file, whole or in part.
func (s *Sandbox) ReadFile(ctx context.Context, path string, options *ReadFileOptions) ([]byte, error) {
	if options == nil {
		options = &ReadFileOptions{}
	}
	if err := checkNumbers(options); err != nil {
		return nil, err
	}
	query := url.Values{"path": {path}}
	if options.Offset != 0 {
		query.Set("offset", strconv.FormatInt(options.Offset, 10))
	}
	if options.Length != nil {
		query.Set("length", strconv.FormatInt(*options.Length, 10))
	}
	return download(ctx, s.client, readFileRoute(s.id), query, part{offset: options.Offset, length: options.Length})
}

// WriteFileOptions is how a file is written.
type WriteFileOptions struct {
	// The file's permission bits. Nil is the sandbox's default.
	Mode *fs.FileMode
	// The SHA-256, in hex, that the file must have now to be replaced.
	Replaces string
}

// WriteFile replaces a file with exactly this data, or changes nothing.
func (s *Sandbox) WriteFile(ctx context.Context, path string, data []byte, options *WriteFileOptions) (*FileWritten, error) {
	query := url.Values{}
	if options != nil && options.Mode != nil {
		query.Set("mode", strconv.FormatUint(uint64(unixBits(*options.Mode)), 8))
	}
	if options != nil && options.Replaces != "" {
		query.Set("if_sha256", options.Replaces)
	}
	return s.write(ctx, path, query, data)
}

func (s *Sandbox) write(ctx context.Context, path string, query url.Values, data []byte) (*FileWritten, error) {
	digest := sha256.Sum256(data)
	query.Set("path", path)
	query.Set("length", strconv.Itoa(len(data)))
	query.Set("sha256", hex.EncodeToString(digest[:]))
	return uploaded[FileWritten](ctx, s.client, writeFileRoute(s.id), query, data)
}

// ListFilesOptions is which page of a list of files is read.
type ListFilesOptions struct {
	// How many levels under the path the list has. Zero is the path alone, and nil is one level.
	Depth *int
	// The most entries in the page. Nil is as many as the install gives.
	Limit *int
	// The Cursor of the page before.
	Cursor string
}

// ListFiles reads what a path is, and one page of what is under it. It does not follow links.
func (s *Sandbox) ListFiles(ctx context.Context, path string, options *ListFilesOptions) (*FileList, error) {
	if options == nil {
		options = &ListFilesOptions{}
	}
	if err := checkNumbers(options); err != nil {
		return nil, err
	}
	query := listingOf(path, options.Depth)
	if options.Limit != nil {
		query.Set("limit", strconv.Itoa(*options.Limit))
	}
	return send(ctx, s.client, listFilesCall(s.id), pageAt(query, options.Cursor))
}

// FilesOptions is which files a list gives.
type FilesOptions struct {
	// How many levels under the path the list has. Nil is one level.
	Depth *int
}

// Files lists every entry under a path, depth first. It reads each page when the loop needs it.
func (s *Sandbox) Files(ctx context.Context, path string, options *FilesOptions) iter.Seq2[FileEntry, error] {
	if options == nil {
		options = &FilesOptions{}
	}
	if err := checkNumbers(options); err != nil {
		return failing[FileEntry](err)
	}
	query := listingOf(path, options.Depth)
	return pages(0, func(cursor string) ([]FileEntry, string, error) {
		page, err := send(ctx, s.client, listFilesCall(s.id), pageAt(query, cursor))
		if err != nil {
			return nil, "", err
		}
		return page.Entries, page.Cursor, nil
	})
}

func listingOf(path string, depth *int) url.Values {
	query := url.Values{"path": {path}}
	if depth != nil {
		query.Set("depth", strconv.Itoa(*depth))
	}
	return query
}

// DeleteFileOptions is what a delete removes.
type DeleteFileOptions struct {
	// Whether a directory is removed with everything under it.
	Recursive bool
}

// DeleteFile removes a file, a link or a directory, and says if something was there.
func (s *Sandbox) DeleteFile(ctx context.Context, path string, options *DeleteFileOptions) (*FileDeleted, error) {
	query := url.Values{"path": {path}}
	if options != nil && options.Recursive {
		query.Set("recursive", "true")
	}
	return send(ctx, s.client, deleteFileCall(s.id), query)
}
