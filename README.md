# WhaleTUI - Docker CLI Dashboard

[![Go Version](https://img.shields.io/badge/Go-1.26.11+-blue.svg)](https://golang.org)
[![License](https://img.shields.io/badge/License-GNU%20AGPL%20v3-blue.svg)](LICENSE)
[![Platform](https://img.shields.io/badge/Platform-Cross--Platform-blue.svg)]()
[![Docker](https://img.shields.io/badge/Docker-Required-blue.svg)](https://docker.com)

A terminal-based Docker management tool inspired by k9s, providing an intuitive and powerful interface for managing Docker containers, images, volumes, and networks with a modern, responsive TUI.

## ✨ Features

- **Container Management** - View, start, stop, restart, and manage containers
- **Image Management** - Browse, pull, remove, and inspect Docker images
- **Volume Management** - Manage Docker volumes and their data
- **Network Management** - Configure and manage Docker networks
- **Real-time Search & Filtering** - Quick search across all views with `/` key
- **Real-time Monitoring** - Live updates of container status and resource usage
- **Theme Support** - Customizable color schemes and UI appearance
- **Column Configuration** - Customize table columns with:
                          responsive widths, alignment, and visibility
- **Remote Host Support** - Connect to remote Docker hosts via SSH
- **Log Viewing** - Real-time container logs with search and filtering

## 🚀 Quick Start

### Prerequisites

- **Docker Desktop** or **Docker Engine** - [Download Docker](https://docker.com/products/docker-desktop/)
- **Cross-platform support**: Windows, Linux, macOS

> **Note:** You only need Go 1.26.11 or later if you want to build from source.
Pre-built binaries do not require Go to be installed.

### Installation

For detailed installation instructions, visit our [Installation Guide](https://wikczerski.github.io/whaletui/docs/installation).

**Quick commands:**

```bash
# Clone and build
git clone https://github.com/wikczerski/whaletui.git
cd whaletui
go build -o whaletui

# Run
./whaletui
```

**Pre-built binaries:** Available on the [Releases](https://github.com/wikczerski/whaletui/releases) page.

## Usage

### Basic Commands

1. **Launch whaletui** - Run `./whaletui` (or `whaletui.exe` on Windows)

2. **Navigate the Interface** - Use arrow keys, Tab, and Enter to navigate

3. **Container Operations** - Select containers and use keyboard shortcuts for actions

4. **Search & Filter** - Press `/` to search and filter items across all views

On the Containers, Images, Networks, and Volumes tables, press `f` to filter, `t` to sort by a visible column, or `?` for keyboard help. Press `h` on a selected row to see image layers or recent events retained by Docker. Press `n` on Containers, Networks, or Volumes to start a create command.

Use `:pull alpine:3.22` to pull an image through the connected Docker engine. For a private registry, sign in with `docker login` on the machine running WhaleTUI. WhaleTUI uses the matching credentials from that machine's Docker config or credential helper. Sending credentials to the Docker engine requires SSH, verified TLS, or a local Docker socket. Use `:pull --anonymous IMAGE` to skip credential lookup.

Create resources from command mode:

```text
:create container demo alpine:3.22 echo "hello world"
:create container -it interactive alpine:3.22 sh
:create volume demo-data local
:create network demo-net bridge
```

Container creation leaves the container stopped. Select it and press `s` to start it. Press `a` to attach your terminal to a running container, and press **Ctrl+]** to return to WhaleTUI while the container keeps running. Containers created without open stdin support output-only attach. Press `A` for the command-by-command shell or `e` to run a single command.

Press `m` for live container CPU, memory, network, and disk usage. In the logs view, press `f` to follow the latest 100 lines, `/` to filter them, or `s` to save them in the current directory.

### Docker workflows

Press **F2** or enter `:docker` to open the workflow list. Press Enter on a row to edit its command. Press Esc to close output or stop following a stream. These workflows use the Docker CLI on your PATH. Compose workflows also need the Docker Compose plugin.

| Workflow | Example |
|---|---|
| Create a container with runtime settings | `:create container -p 8080:80 -e MODE=prod --mount type=volume,source=data,target=/data --network app --restart unless-stopped --memory 256m --cpus 0.5 web nginx` |
| Manage Compose projects and services | `:compose` lists projects. Enter opens services. Use `u` for up, `d` for down, `b` to rebuild, `s` to scale, or `l` for combined logs. |
| Work with a Compose file directly | `:compose -f compose.yaml -p myproject up`. Put project options before the action and use `services`, `rebuild`, `scale web=3`, or `logs --follow --since 30m` as needed. |
| Deploy to Swarm | `:swarm stack deploy -c compose.yaml mystack`. Use `:swarm service create`, `update`, or `rollback` and `:swarm secret` or `:swarm config` with Docker CLI arguments. |
| Configure or attach a network | `:network create --subnet 172.30.0.0/24 app`, `:network connect app web`, `:network disconnect app web` |
| Browse and archive volume files | `:volume browse data`, `:volume backup data data.tar`, `:volume restore data data.tar` |
| Build, publish, and transfer images | `:image build -t myapp .`, `:image tag myapp registry.example/app:1`, `:image push registry.example/app:1`, `:image history myapp`, `:image save -o myapp.tar myapp`, `:image load -i myapp.tar` |
| Switch engines and inspect usage | `:context` lists saved contexts. Enter switches the dashboard for the current session. Use `:engine events --since 10m`, `:engine df`, or `:engine prune`. |
| Stream a time range of container logs | `:container logs --follow --since 30m --tail 200 web`. Use Docker's `--until` option for an end time. |

Compose files, build inputs, and archives are resolved on the machine running WhaleTUI. Volume workflows use a disposable `busybox:1.37` container on a Linux engine. Backups preserve the current files as a tar archive. Restore extracts into the existing volume and can overwrite matching files.

SSH workflows require Docker CLI access to the same engine. For connections made with a custom WhaleTUI SSH key or password, switch to a Docker context with CLI-accessible credentials.

### Swarm service tasks

Connect to a Swarm manager, enter `:services`, select a service, and press `t`. WhaleTUI shows the service's running, pending, and historical tasks with their nodes and state. Press Enter for task details, `l` for that task's logs, or Esc to return to the service list.

Tasks on the connected engine support the regular container actions. To use the same actions on another node, add an entry keyed by its Swarm node ID to `~/.whaletui/config.json`. Use a saved Docker context or specify a host directly:

```json
{
  "swarm_nodes": {
    "<worker-id-for-context>": { "context": "swarm-worker-1" },
    "<worker-id-for-ssh>": {
      "host": "ssh://operator@worker-2/var/run/docker.sock",
      "ssh_key_path": "/path/to/private-key"
    },
    "<worker-id-for-tls>": {
      "host": "tcp://worker-3:2376",
      "tls_path": "/path/to/docker-certs"
    }
  }
}
```

SSH uses the local OpenSSH known-hosts file. For a direct TCP endpoint, the TLS directory contains `ca.pem` and, when client authentication is required, `cert.pem` and `key.pem`. WhaleTUI verifies the connected engine reports the configured Swarm node ID. Tasks on unconfigured or unavailable nodes still show cluster details and manager-provided task logs when the logging driver supports them.

Stopping or removing a task container can cause Swarm to start a replacement. Use the service's scale action to change the desired replica count.

### Search & Filtering

WhaleTUI includes powerful search functionality:

- **Quick Search**: Press `/` to enter search mode
- **Real-time Filtering**: Search updates as you type
- **Cross-column Search**: Search across all visible columns
- **Search Persistence**: Press `Enter` to keep search active
- **Search Restoration**: Press `/` again to restore previous search
- **Clear Search**: Press `ESC` to clear and return to full view

### Remote Host Connection

whaletui supports connecting to remote Docker hosts using the `connect` subcommand:

```bash
# Basic SSH connection
./whaletui connect --host 192.168.1.100 --user admin

# With a custom SSH port
./whaletui connect --host ssh://admin@192.168.1.100:2222

# With additional options
./whaletui connect --host 192.168.1.100 --user admin --refresh 10 --log-level DEBUG

# Direct TCP connection to an explicitly configured Docker endpoint
./whaletui connect --host tcp://127.0.0.1:2375
```

SSH connections use the remote Unix Docker socket. The SSH server must allow Unix-socket forwarding, the account must have access to Docker, and the verified server key must be in the local OpenSSH known-hosts file. For a non-default Docker socket, append its absolute path to the SSH URL, for example `ssh://user@host/home/user/.colima/default/docker.sock`. Set `DOCKER_HOST` to use a custom socket when running WhaleTUI locally.

### Command Line Options

- `whaletui` - Start with local Docker instance (default)
- `whaletui connect` - Connect to a remote Docker host via SSH
- `whaletui theme` - Manage theme configuration
- `whaletui --help` - Show help and available options

### 🎨 Theme Configuration

whaletui supports multiple theme formats for customizing the UI appearance:

**JSON Theme Example:**

```json
{
  "colors": {
    "primary": "#00ff00",
    "secondary": "#ff00ff",
    "background": "#000000",
    "text": "#ffffff"
  }
}
```

**YAML Theme Example:**

```yaml
colors:
  primary: "#00ff00"
  secondary: "#ff00ff"
  background: "#000000"
  text: "#ffffff"
```

**Apply a theme:**

```bash
whaletui --theme config/custom-theme.yaml
whaletui --theme config/theme.json
```

### 📊 Column Configuration

Customize table columns with responsive widths, alignment, and visibility controls:

**YAML Configuration Example:**

```yaml
tableLimits:
  views:
    containers:
      columns:
        name:
          width_percent: 40
          min_width: 20
          max_width: 60
          alignment: "left"
          display_name: "Container Name"
        status:
          width_percent: 20
          alignment: "right"
        ports:
          width_percent: 25
          visible: true
```

**Key Features:**

- **Percentage-based widths** with min/max constraints
- **Per-view configurations** for different data types
- **Column visibility control** to show/hide specific columns
- **Custom alignment** (left, right, center) for better readability
- **Display name customization** for column headers

For detailed configuration options, see our [Column Configuration Guide](https://wikczerski.github.io/whaletui/docs/concepts/column-configuration) and [Configuration Examples](https://wikczerski.github.io/whaletui/docs/concepts/configuration-examples).

## 📚 Documentation

- **[Installation Guide](https://wikczerski.github.io/whaletui/docs/installation)** - Setup and installation instructions
- **[Quick Start Guide](https://wikczerski.github.io/whaletui/docs/quick-start)** - Get up and running quickly
- **[Column Configuration](https://wikczerski.github.io/whaletui/docs/concepts/column-configuration)** - Customize table columns and layouts
- **[Configuration Examples](https://wikczerski.github.io/whaletui/docs/concepts/configuration-examples)** - Practical configuration examples
- **[Docker Concepts](https://wikczerski.github.io/whaletui/docs/concepts/containers)** - Learn about Docker management with WhaleTUI

## 🏗️ Architecture

whaletui follows a modular architecture with clear separation of concerns:

```
whaletui/
├── cmd/           # Command line interface
├── internal/      # Internal application logic
│   ├── app/       # Application core
│   ├── config/    # Configuration management
│   ├── docker/    # Docker client operations
│   ├── services/  # Business logic services
│   └── ui/        # Terminal UI components
├── config/        # Configuration files
└── docs/          # Documentation
```

## 🛠️ Development

### Building from Source

```bash
# Basic build
go build -o whaletui

# Cross-platform builds
GOOS=windows GOARCH=amd64 go build -o whaletui.exe
GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o whaletui
```

### Running Tests

```bash
go test ./...
```

The Docker integration tests create and remove their own fixtures. With `alpine:3.22` available on a test engine, set `WHALETUI_TEST_DOCKER_HOST` to its URL and run `go test ./internal/app -run "^Test(DockerIntegration|ContainerTerminalIntegration)$"`. Setting `WHALETUI_TEST_SSH_HOST` to a Docker SSH URL enables the read-only SSH smoke test.

Set `WHALETUI_TEST_SWARM_HOST` to the Docker URL of a disposable Swarm manager with the fixture image and run `go test ./internal/app -run "^TestSwarmIntegration$"`. The test temporarily pauses the manager and restores its availability. To test removing a departed fixture worker, also set `WHALETUI_TEST_SWARM_WORKER_ID` to that worker's ID. To exercise authenticated pulls in the dashboard test, set `WHALETUI_TEST_REGISTRY_REF` to a private fixture image and point `DOCKER_CONFIG` to the fixture credentials.

The two-node dashboard test also needs `WHALETUI_TEST_SWARM_TASK_WORKER_HOST`. With `alpine:3.22` on both disposable nodes, run `go test ./internal/app -run "^TestSwarmTaskContainerActionsIntegration$"` to exercise local and worker task actions, replacement, and navigation.

### Local Development

```bash
# Run locally
./whaletui

# Connect to remote host for testing
./whaletui connect --host 192.168.1.100 --user admin

# Run with debug logging
./whaletui --log-level DEBUG

# Run with custom refresh rate
./whaletui --refresh 10

# Full remote connection with options
./whaletui connect --host ssh://admin@192.168.1.100:2222 --refresh 10 --log-level DEBUG
```

## Contributing

We welcome contributions! Please see our [Contributing Guide](CONTRIBUTING.md) for details.

## License

This project is licensed under the GNU Affero General Public License v3.0 - see the [LICENSE](LICENSE) file for details.

## Acknowledgments

- Inspired by [k9s](https://k9scli.io/) for Kubernetes management
- Built with [tview](https://github.com/rivo/tview) for the terminal UI
- Uses [tcell](https://github.com/gdamore/tcell) for terminal handling
