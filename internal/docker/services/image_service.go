package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/moby/moby/api/pkg/authconfig"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/registry"
	"github.com/moby/moby/client"
	domaintypes "github.com/wikczerski/whaletui/internal/docker/types"
	"github.com/wikczerski/whaletui/internal/docker/utils"
)

// ImageService handles image-related operations
type ImageService struct {
	cli                 *client.Client
	pullClient          *client.Client
	log                 *slog.Logger
	registryAuthAllowed bool
}

// NewImageService creates a new ImageService
func NewImageService(
	cli, pullClient *client.Client,
	log *slog.Logger,
	secureRemote bool,
) *ImageService {
	scheme, _, _ := strings.Cut(cli.DaemonHost(), "://")
	return &ImageService{
		cli:                 cli,
		pullClient:          pullClient,
		log:                 log,
		registryAuthAllowed: secureRemote || scheme == "unix" || scheme == "npipe",
	}
}

// Close closes the dedicated image pull transport.
func (s *ImageService) Close() error {
	if s.pullClient == s.cli {
		return nil
	}
	return s.pullClient.Close()
}

// ListImages lists all images
func (s *ImageService) ListImages(ctx context.Context) ([]domaintypes.Image, error) {
	images, err := s.getImageList(ctx)
	if err != nil {
		return nil, err
	}

	result := s.convertToImages(images)
	utils.SortImagesByCreationTime(result)
	return result, nil
}

// PullImage downloads an image and checks the daemon’s progress stream for errors.
func (s *ImageService) PullImage(ctx context.Context, reference string) error {
	auth, err := imageRegistryCredentials(ctx, reference)
	if err != nil {
		return err
	}
	return s.pull(ctx, reference, auth)
}

// PullImageAnonymous downloads an image without reading registry credentials.
func (s *ImageService) PullImageAnonymous(ctx context.Context, reference string) error {
	return s.pull(ctx, reference, registry.AuthConfig{})
}

// InspectImage inspects an image
func (s *ImageService) InspectImage(ctx context.Context, id string) (map[string]any, error) {
	imageInfo, err := s.cli.ImageInspect(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("image inspect failed %s: %w", id, err)
	}
	return utils.MarshalToMap(imageInfo.InspectResponse)
}

// RemoveImage removes an image
func (s *ImageService) RemoveImage(ctx context.Context, id string, force bool) error {
	if err := utils.ValidateID(id, "image ID"); err != nil {
		return err
	}

	opts := client.ImageRemoveOptions{
		Force:         force,
		PruneChildren: true, // Remove dependent images by default
	}

	_, err := s.cli.ImageRemove(ctx, id, opts)
	if err != nil {
		return fmt.Errorf("failed to remove image %s: %w", id, err)
	}

	return nil
}

// Helper methods

func (s *ImageService) pull(ctx context.Context, reference string, auth registry.AuthConfig) error {
	var encoded string
	if auth != (registry.AuthConfig{}) {
		if !s.registryAuthAllowed {
			return errors.New(
				"registry credentials require SSH, verified TLS, or a local Docker socket",
			)
		}
		var err error
		encoded, err = authconfig.Encode(auth)
		if err != nil {
			return errors.New("could not encode Docker registry credentials")
		}
	}
	stream, err := s.pullClient.ImagePull(
		ctx,
		reference,
		client.ImagePullOptions{RegistryAuth: encoded},
	)
	if err != nil {
		return imagePullError(ctx, reference, encoded, auth, err)
	}
	defer func() { _ = stream.Close() }()
	if err := readPullProgress(stream); err != nil {
		return imagePullError(ctx, reference, encoded, auth, err)
	}
	return nil
}

func imagePullError(
	ctx context.Context,
	reference, encoded string,
	auth registry.AuthConfig,
	err error,
) error {
	if ctx.Err() != nil {
		return fmt.Errorf("pull %s: %w", reference, ctx.Err())
	}
	if encoded == "" {
		return fmt.Errorf("pull %s: %w", reference, err)
	}
	return fmt.Errorf("pull %s: %s", reference, redactPullError(err.Error(), encoded, auth))
}

func redactPullError(message, encoded string, auth registry.AuthConfig) string {
	for _, secret := range []string{encoded, auth.Password, auth.IdentityToken, auth.RegistryToken} {
		if secret != "" {
			message = strings.ReplaceAll(message, secret, "[redacted]")
		}
	}
	return message
}

func readPullProgress(stream io.Reader) error {
	decoder := json.NewDecoder(stream)
	for {
		var progress struct {
			Error       string
			ErrorDetail struct{ Message string }
		}
		if err := decoder.Decode(&progress); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("read pull progress: %w", err)
		}
		if message := progress.ErrorDetail.Message; message != "" {
			return errors.New(message)
		}
		if progress.Error != "" {
			return errors.New(progress.Error)
		}
	}
}

func (s *ImageService) getImageList(ctx context.Context) ([]image.Summary, error) {
	result, err := s.cli.ImageList(ctx, client.ImageListOptions{})
	return result.Items, err
}

func (s *ImageService) convertToImages(images []image.Summary) []domaintypes.Image {
	result := make([]domaintypes.Image, 0, len(images))
	for i := range images {
		img := &images[i]
		result = append(result, s.convertImage(img))
	}
	return result
}

func (s *ImageService) convertImage(img *image.Summary) domaintypes.Image {
	repo, tag := utils.ParseImageRepository(img.RepoTags)
	size := utils.FormatSize(img.Size)
	return domaintypes.Image{
		ID:         img.ID[7:19], // Remove "sha256:" prefix and truncate
		Repository: repo,
		Tag:        tag,
		Size:       size,
		Created:    time.Unix(img.Created, 0),
		Containers: int(img.Containers),
	}
}
