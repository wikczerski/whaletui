package ui

import (
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/wikczerski/whaletui/internal/ui/handlers"
)

var dockerWorkflowHelp = [][]string{
	{"Container", "create container --publish 8080:80 --env MODE=prod --mount type=volume,source=data,target=/data --network app --restart unless-stopped --memory 256m --cpus 0.5 web nginx"},
	{"Container logs", "container logs --follow --since 30m --tail 200 CONTAINER"},
	{"Compose projects", "compose"},
	{"Compose services", "compose -p PROJECT -f compose.yaml services"},
	{"Compose up", "compose -p PROJECT -f compose.yaml up"},
	{"Compose down", "compose -p PROJECT -f compose.yaml down"},
	{"Compose rebuild", "compose -p PROJECT -f compose.yaml rebuild"},
	{"Compose scale", "compose -p PROJECT -f compose.yaml scale SERVICE=3"},
	{"Compose logs", "compose -p PROJECT -f compose.yaml logs --follow --since 30m"},
	{"Create service", "swarm service create --name web --replicas 2 nginx"},
	{"Edit service", "swarm service update --image nginx:stable SERVICE"},
	{"Roll back service", "swarm service rollback SERVICE"},
	{"Deploy stack", "swarm stack deploy -c compose.yaml STACK"},
	{"Swarm stacks", "swarm stack ls"},
	{"Swarm secrets", "swarm secret ls"},
	{"Create secret", "swarm secret create SECRET FILE"},
	{"Remove secret", "swarm secret rm SECRET"},
	{"Swarm configs", "swarm config ls"},
	{"Create config", "swarm config create CONFIG FILE"},
	{"Remove config", "swarm config rm CONFIG"},
	{"Create network", "network create --driver bridge --subnet 172.30.0.0/24 NETWORK"},
	{"Connect network", "network connect NETWORK CONTAINER"},
	{"Disconnect network", "network disconnect NETWORK CONTAINER"},
	{"Browse volume", "volume browse VOLUME"},
	{"Back up volume", "volume backup VOLUME backup.tar"},
	{"Restore volume", "volume restore VOLUME backup.tar"},
	{"Build image", "image build -t IMAGE ."},
	{"Tag image", "image tag SOURCE TARGET"},
	{"Push image", "image push IMAGE"},
	{"Image layers", "image history --no-trunc IMAGE"},
	{"Save image", "image save --output image.tar IMAGE"},
	{"Load image", "image load --input image.tar"},
	{"Docker contexts", "context"},
	{"Docker events", "engine events --since 10m"},
	{"Disk usage", "engine df --verbose"},
	{"Prune", "engine prune"},
}

func (page *workflowPage) showWorkflowHelp() {
	page.showTable([]string{"Workflow", "Example command"}, dockerWorkflowHelp, "Enter  Edit command   Esc  Close",
		func(row int) { page.editCommand(dockerWorkflowHelp[row][1]) }, nil)
}

func (page *workflowPage) showWorkflowTable(workflow handlers.Workflow, data, related string) {
	switch workflow.View {
	case "contexts":
		rows := make([][]string, 0)
		for _, name := range strings.Fields(data) {
			rows = append(rows, []string{name})
		}
		page.showTable([]string{"Context"}, rows, "Enter  Switch context   Esc  Close", func(row int) {
			page.open(handlers.Workflow{Title: "Switching Docker context", Context: rows[row][0]})
		}, nil)
	case "compose-projects":
		page.showComposeProjects(data, strings.Fields(related))
	case "compose-services":
		page.showComposeServices(workflow, data, strings.Fields(related))
	}
}

type composeProjectRow struct {
	Name        string
	Status      string
	ConfigFiles string
}

func (page *workflowPage) showComposeProjects(data string, containerProjects []string) {
	projects, err := decodeWorkflowRows[composeProjectRow](data)
	if err != nil {
		page.finish("Read Compose projects: " + err.Error())
		return
	}
	counts := make(map[string]int, len(projects))
	for _, name := range containerProjects {
		counts[name]++
	}
	rows := make([][]string, 0, len(projects))
	for _, project := range projects {
		rows = append(rows, []string{project.Name, project.Status, strconv.Itoa(counts[project.Name]), project.ConfigFiles})
	}
	page.showTable([]string{"Project", "Status", "Containers", "Compose files"}, rows,
		"Enter Services  F5 Refresh  u Up  d Down  b Rebuild  s Scale  l Logs  Esc Close",
		func(row int) { page.openCompose(projectOptions(projects[row]), "services") },
		func(row int, key rune) { page.composeKey(projectOptions(projects[row]), "", key) })
}

func projectOptions(project composeProjectRow) []string {
	options := []string{"-p", project.Name}
	for _, file := range strings.Split(project.ConfigFiles, ",") {
		if file != "" {
			options = append(options, "-f", file)
		}
	}
	return options
}

type composeServiceRow struct {
	ID      string
	Service string
	Name    string
	Image   string
	State   string
	Status  string
}

func (page *workflowPage) showComposeServices(workflow handlers.Workflow, data string, declared []string) {
	services, err := decodeWorkflowRows[composeServiceRow](data)
	if err != nil {
		page.finish("Read Compose services: " + err.Error())
		return
	}
	listed := make(map[string]bool, len(services))
	for _, service := range services {
		listed[service.Service] = true
	}
	for _, name := range declared {
		if !listed[name] {
			services = append(services, composeServiceRow{Service: name, State: "Not created"})
		}
	}
	rows := make([][]string, 0, len(services))
	for _, service := range services {
		rows = append(rows, []string{service.Service, service.Name, service.Image, service.State, service.Status})
	}
	page.showTable([]string{"Service", "Container", "Image", "State", "Status"}, rows,
		"Enter Service logs  l Project logs  s Scale  Backspace Projects  F5 Refresh\n"+
			"S Start  X Stop  R Restart  D Remove  L Container logs",
		func(row int) {
			page.openCompose(workflow.Compose, "logs", "--follow", "--tail", "100", services[row].Service)
		},
		func(row int, key rune) {
			switch key {
			case 'l':
				page.composeKey(workflow.Compose, "", key)
			case 's':
				page.composeKey(workflow.Compose, services[row].Service, key)
			case 'S', 'X', 'R', 'D', 'L':
				page.composeContainerKey(services[row], key)
			}
		})
}

func (page *workflowPage) composeContainerKey(row composeServiceRow, key rune) {
	if row.ID == "" {
		page.ui.ShowInfo("This service has no container.")
		return
	}
	if key == 'L' {
		page.open(handlers.Workflow{Title: "Container logs", Args: []string{
			"container", "logs", "--follow", "--tail", "100", "--", row.ID,
		}})
		return
	}
	service := page.ui.GetContainerService()
	if service == nil {
		page.ui.ShowInfo("Container operations are unavailable.")
		return
	}
	actions := map[rune]rune{'S': 's', 'X': 'S', 'R': 'r', 'D': 'd'}
	handler := handlers.NewActionHandlers(page.ui)
	handler.HandleContainerAction(actions[key], row.ID, row.Name, service, func() {
		if page.ctx.Err() == nil {
			page.refresh()
		}
	})
}

func (page *workflowPage) composeKey(options []string, service string, key rune) {
	switch key {
	case 'u':
		page.openCompose(options, "up")
	case 'd':
		page.openCompose(options, "down")
	case 'b':
		page.openCompose(options, "rebuild")
	case 'l':
		page.openCompose(options, "logs", "--follow", "--tail", "100")
	case 's':
		command := []string{"compose"}
		for _, option := range options {
			command = append(command, quoteWorkflowArg(option))
		}
		if service == "" {
			service = "SERVICE"
		}
		page.editCommand(strings.Join(command, " ") + " scale " + quoteWorkflowArg(service) + "=")
	}
}

func (page *workflowPage) openCompose(options []string, action ...string) {
	args := append(append([]string(nil), options...), action...)
	workflow, err := handlers.ParseWorkflow("compose", args)
	if err != nil {
		page.finish(err.Error())
		return
	}
	page.open(workflow)
}

func quoteWorkflowArg(arg string) string {
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}

func (page *workflowPage) open(workflow handlers.Workflow) {
	page.close()
	page.ui.OpenWorkflow(workflow)
}

func (page *workflowPage) editCommand(command string) {
	page.close()
	page.ui.commandHandler.EnterWithText(command)
}

func (page *workflowPage) showTable(headers []string, rows [][]string, footer string, selected func(int), key func(int, rune)) {
	if len(rows) == 0 {
		page.finish("No results.")
		return
	}
	table := tview.NewTable().SetFixed(1, 0).SetSelectable(true, false)
	for col, header := range headers {
		table.SetCell(0, col, tview.NewTableCell(header).SetSelectable(false).SetAttributes(tcell.AttrBold))
	}
	for row, columns := range rows {
		for col, value := range columns {
			table.SetCell(row+1, col, tview.NewTableCell(tview.Escape(cleanWorkflowOutput(value))))
		}
	}
	if selected != nil {
		table.SetSelectedFunc(func(row, _ int) {
			if row > 0 && row <= len(rows) {
				selected(row - 1)
			}
		})
	}
	if key != nil {
		table.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
			if row, _ := table.GetSelection(); row > 0 && row <= len(rows) && event.Key() == tcell.KeyRune {
				key(row-1, event.Rune())
			}
			return event
		})
	}
	// Keep the output pane available if a table action encounters an error.
	page.body.RemoveItem(page.output).RemoveItem(page.footer)
	page.body.AddItem(table, 0, 1, true).AddItem(page.footer, 1+strings.Count(footer, "\n"), 0, false)
	page.footer.SetText(footer)
	table.Select(1, 0)
	page.ui.app.SetFocus(table)
}

// Compose versions emit either an array or a sequence of JSON objects for ps.
func decodeWorkflowRows[T any](data string) ([]T, error) {
	data = strings.TrimSpace(data)
	var rows []T
	if strings.HasPrefix(data, "[") {
		err := json.Unmarshal([]byte(data), &rows)
		return rows, err
	}
	decoder := json.NewDecoder(strings.NewReader(data))
	for {
		var row T
		err := decoder.Decode(&row)
		if errors.Is(err, io.EOF) {
			return rows, nil
		}
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
}
