package sahara

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"net/url"
	"time"
)

// CopyFS copies a tree of files, directories and links into a directory, which is made if it is missing.
// It replaces files of the same name and removes no others. The answer is about the archive that was sent.
func (s *Sandbox) CopyFS(ctx context.Context, path string, tree fs.FS) (*FileWritten, error) {
	archive, err := pack(ctx, tree)
	if err != nil {
		return nil, fmt.Errorf("%w: the tree cannot be packed: %w", ErrNotSent, err)
	}
	return s.write(ctx, path, url.Values{"unpack": {"tar"}}, archive)
}

func pack(ctx context.Context, tree fs.FS) ([]byte, error) {
	var archive bytes.Buffer
	writer := tar.NewWriter(&archive)
	err := fs.WalkDir(tree, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ended := endOf(ctx); ended != nil {
			return ended
		}
		if name == "." {
			return nil
		}
		return packEntry(writer, tree, name, entry)
	})
	if err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return archive.Bytes(), nil
}

func packEntry(writer *tar.Writer, tree fs.FS, name string, entry fs.DirEntry) error {
	info, err := entry.Info()
	if err != nil {
		return err
	}
	header := &tar.Header{Name: name, Mode: int64(unixBits(info.Mode())), Format: tar.FormatGNU}
	if modified := info.ModTime(); !modified.IsZero() {
		header.ModTime = time.Unix(modified.Unix(), 0)
	}
	var body []byte
	switch info.Mode().Type() {
	case 0:
		header.Typeflag = tar.TypeReg
		body, err = fs.ReadFile(tree, name)
		header.Size = int64(len(body))
	case fs.ModeDir:
		header.Typeflag = tar.TypeDir
		header.Name += "/"
	case fs.ModeSymlink:
		header.Typeflag = tar.TypeSymlink
		header.Linkname, err = fs.ReadLink(tree, name)
	default:
		return fmt.Errorf("%s is not a file, a directory or a link: it is %v", name, info.Mode())
	}
	if err != nil {
		return err
	}
	if err := writer.WriteHeader(header); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	_, err = writer.Write(body)
	return err
}
