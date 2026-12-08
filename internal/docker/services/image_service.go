package services

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/api/types/registry"
	"github.com/docker/docker/client"
	domaintypes "github.com/wikczerski/whaletui/internal/docker/types"
	"github.com/wikczerski/whaletui/internal/docker/utils"
)

// ImageService handles image-related operations
type ImageService struct {
	cli                 *client.Client
	log                 *slog.Logger
	pullScheme          string
	registryAuthAllowed bool
}

// NewImageService creates a new ImageService
func NewImageService(cli *client.Client, log *slog.Logger, tlsConfig *tls.Config, sshTunnel bool) *ImageService {
	scheme, _, _ := strings.Cut(cli.DaemonHost(), "://")
	clientScheme := "http"
	if tlsConfig != nil {
		clientScheme = "https"
	}
	return &ImageService{
		cli:        cli,
		log:        log,
		pullScheme: clientScheme,
		registryAuthAllowed: sshTunnel || scheme == "unix" || scheme == "npipe" ||
			(tlsConfig != nil && !tlsConfig.InsecureSkipVerify),
	}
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

func (s *ImageService) pull(ctx context.Context, reference string, auth registry.AuthConfig) error {
	httpClient := s.cli.HTTPClient()
	httpClient.Timeout = 0 // The caller supplies the deadline for the download.
	var encoded string
	if auth != (registry.AuthConfig{}) {
		if !s.registryAuthAllowed {
			return errors.New("registry credentials require SSH, verified TLS, or a local Docker socket")
		}
		var err error
		encoded, err = registry.EncodeAuthConfig(auth)
		if err != nil {
			return errors.New("could not encode Docker registry credentials")
		}
	}
	pullClient, err := client.NewClientWithOpts(
		client.WithHost(s.cli.DaemonHost()),
		client.WithScheme(s.pullScheme),
		client.WithHTTPClient(httpClient),
		client.WithAPIVersionNegotiation(),
	)
	if err != nil {
		return err
	}
	stream, err := pullClient.ImagePull(ctx, reference, image.PullOptions{RegistryAuth: encoded})
	if err != nil {
		return imagePullError(ctx, reference, encoded, auth, err)
	}
	defer func() { _ = stream.Close() }()
	if err := readPullProgress(stream); err != nil {
		return imagePullError(ctx, reference, encoded, auth, err)
	}
	return nil
}

func imagePullError(ctx context.Context, reference, encoded string, auth registry.AuthConfig, err error) error {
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

// InspectImage inspects an image
func (s *ImageService) InspectImage(ctx context.Context, id string) (map[string]any, error) {
	imageInfo, err := s.cli.ImageInspect(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("image inspect failed %s: %w", id, err)
	}
	return utils.MarshalToMap(imageInfo)
}

// RemoveImage removes an image
func (s *ImageService) RemoveImage(ctx context.Context, id string, force bool) error {
	if err := utils.ValidateID(id, "image ID"); err != nil {
		return err
	}

	opts := image.RemoveOptions{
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

func (s *ImageService) getImageList(ctx context.Context) ([]image.Summary, error) {
	opts := image.ListOptions{}
	return s.cli.ImageList(ctx, opts)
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
