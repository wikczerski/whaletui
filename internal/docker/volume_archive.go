package docker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var (
	dockerVolumeName  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]+$`)
	dockerContainerID = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// RunVolumeWorkflow accesses a named volume through a disposable Linux container.
// Archives are streamed directly between Docker and the local filesystem.
func (c *Client) RunVolumeWorkflow(
	ctx context.Context,
	action, name, path string,
	out io.Writer,
) error {
	if !dockerVolumeName.MatchString(name) {
		return fmt.Errorf("invalid Docker volume name %q", name)
	}
	if err := c.RunWorkflow(
		ctx,
		[]string{"volume", "inspect", "--", name},
		nil,
		io.Discard,
		out,
	); err != nil {
		return err
	}

	switch action {
	case "browse":
		return c.runVolumeHelper(ctx, name, "ls", []string{"-laR", "/data"}, nil, out, out)
	case "backup":
		err := exportVolumeArchive(path, func(file *os.File) error {
			return c.runVolumeHelper(
				ctx,
				name,
				"tar",
				[]string{"-cpf", "-", "-C", "/data", "."},
				nil,
				file,
				out,
			)
		})
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, "Saved volume archive to", path)
		return err
	case "restore":
		return c.restoreVolumeArchive(ctx, name, path, out)
	default:
		return fmt.Errorf("unknown volume action %q", action)
	}
}

func (c *Client) runVolumeHelper(
	ctx context.Context,
	name, entrypoint string,
	command []string,
	input io.Reader,
	stdout, stderr io.Writer,
) error {
	mount := "type=volume,source=" + name + ",target=/data,volume-nocopy"
	create := []string{
		"container",
		"create",
		"--network=none",
		"--read-only",
		"--security-opt=no-new-privileges",
	}
	if input == nil {
		mount += ",readonly"
	} else {
		create = append(create, "--interactive")
	}
	create = append(create, "--mount", mount, "--entrypoint", entrypoint, "busybox:1.37")
	var idOutput bytes.Buffer
	if err := c.RunWorkflow(ctx, append(create, command...), nil, &idOutput, stderr); err != nil {
		return err
	}
	id := strings.TrimSpace(idOutput.String())
	if !dockerContainerID.MatchString(id) {
		return errors.New("the Docker did not return a valid volume helper container ID")
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		if err := c.RunWorkflow(
			cleanup,
			[]string{"container", "rm", "--force", id},
			nil,
			io.Discard,
			stderr,
		); err != nil {
			_, _ = fmt.Fprintln(stderr, "Could not remove volume helper", id+":", err)
		}
	}()

	return c.startVolumeHelper(ctx, id, input, stdout, stderr)
}

func (c *Client) startVolumeHelper(
	ctx context.Context,
	id string,
	input io.Reader,
	stdout, stderr io.Writer,
) error {
	start := []string{"container", "start", "--attach"}
	if input != nil {
		start = append(start, "--interactive")
	}
	if err := c.RunWorkflow(ctx, append(start, id), input, stdout, stderr); err != nil {
		return err
	}
	var status bytes.Buffer
	if err := c.RunWorkflow(
		ctx,
		[]string{"container", "wait", id},
		nil,
		&status,
		stderr,
	); err != nil {
		return err
	}
	if exitCode := strings.TrimSpace(status.String()); exitCode != "0" {
		return fmt.Errorf("volume helper exited with status %s", exitCode)
	}
	return nil
}

func exportVolumeArchive(path string, write func(*os.File) error) error {
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("archive already exists: %s", path)
	} else if !os.IsNotExist(err) {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".whaletui-volume-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	writeErr := write(file)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	// Publish only a complete archive, without replacing an existing file.
	return os.Link(file.Name(), path)
}

func (c *Client) restoreVolumeArchive(ctx context.Context, name, path string, out io.Writer) error {
	file, err := os.Open(path) // #nosec G304 -- This is the user-selected archive.
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	if info, err := file.Stat(); err != nil {
		return err
	} else if !info.Mode().IsRegular() {
		return errors.New("volume restore requires a regular tar archive")
	}
	if err := c.runVolumeHelper(
		ctx,
		name,
		"tar",
		[]string{"-xpf", "-", "-C", "/data"},
		file,
		out,
		out,
	); err != nil {
		return fmt.Errorf("restore may have partially modified volume %q: %w", name, err)
	}
	_, err = fmt.Fprintln(out, "Restored archive into", name)
	return err
}
