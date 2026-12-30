package sahara

import (
	"context"
	"fmt"
	"iter"
)

// Image is a handle on one base image. It is safe for concurrent use.
type Image struct {
	client *Client
	name   string
}

// Image makes a handle and sends nothing.
func (c *Client) Image(name string) *Image {
	return &Image{client: c, name: name}
}

// Name is the image's name.
func (i *Image) Name() string { return i.name }

// Format prints the image's name.
func (i *Image) Format(state fmt.State, _ rune) {
	fmt.Fprintf(state, "sahara.Image(%s)", i.name)
}

// ImagesOptions is what a list of images selects.
type ImagesOptions struct {
	// Text that an image's name has to hold.
	Name string
	// Labels that an image has to carry, each with this value.
	Labels map[string]string
}

// Images lists the base images, in the order of their names.
func (c *Client) Images(ctx context.Context, options *ImagesOptions) iter.Seq2[ImageInfo, error] {
	if options == nil {
		options = &ImagesOptions{}
	}
	query := selecting(options.Labels, 0)
	if options.Name != "" {
		query.Set("name", options.Name)
	}
	return pages(0, func(string) ([]ImageInfo, string, error) {
		list, err := send(ctx, c, listImagesCall(), query)
		if err != nil {
			return nil, "", err
		}
		return list.Images, "", nil
	})
}

// Info reads the image.
func (i *Image) Info(ctx context.Context) (*ImageInfo, error) {
	return send(ctx, i.client, readImageCall(i.name), nil)
}

// Import records a version and gives the hashes of the chunks that the install still needs.
// Send them with ImportPack, then import again. With none missing, the version is whole.
func (i *Image) Import(ctx context.Context, fingerprint string, version ImageImport) (missing []string, err error) {
	answer, err := send(ctx, i.client, importImageCall(i.name, fingerprint, version), nil)
	if err != nil {
		return nil, err
	}
	return answer.Missing, nil
}

// ImportPack sends the zstd frames of chunks of a version, one after another.
// The pack's name is the BLAKE3 hash of the data, in lowercase hex.
func (i *Image) ImportPack(ctx context.Context, fingerprint, pack string, data []byte) error {
	_, err := upload(ctx, i.client, importImagePackRoute(i.name, fingerprint, pack), nil, data)
	return err
}

// Disk reads what a version's disk is made of. Chunk reads each of its chunks.
func (i *Image) Disk(ctx context.Context, fingerprint string) (*ImageDisk, error) {
	return send(ctx, i.client, imageDiskCall(i.name, fingerprint), nil)
}

// Chunk reads one chunk of a version's disk, as a zstd frame.
func (i *Image) Chunk(ctx context.Context, fingerprint, hash string) ([]byte, error) {
	return download(ctx, i.client, imageChunkRoute(i.name, fingerprint, hash), nil, part{})
}

// Delete deletes the image with every version of it. It is refused while a sandbox or a snapshot needs one.
func (i *Image) Delete(ctx context.Context) (*Recorded, error) {
	return send(ctx, i.client, deleteImageCall(i.name), nil)
}
