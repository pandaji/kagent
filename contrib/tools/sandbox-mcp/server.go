package main

import (
	"context"
	"net/http"

	"github.com/go-logr/logr"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"sigs.k8s.io/agent-sandbox/clients/go/sandbox"
)

// Server is an http.Handler that implements the MCP Streamable HTTP protocol,
// wrapping the agent-sandbox SDK as six MCP tools.
type Server struct {
	store       *SessionStore
	k8s         *sandbox.K8sHelper
	cfg         Config
	log         logr.Logger
	httpHandler *mcpsdk.StreamableHTTPHandler
}

func NewServer(store *SessionStore, k8s *sandbox.K8sHelper, cfg Config, log logr.Logger) *Server {
	s := &Server{
		store: store,
		k8s:   k8s,
		cfg:   cfg,
		log:   log,
	}

	mcpServer := mcpsdk.NewServer(
		&mcpsdk.Implementation{Name: "sandbox-mcp-server", Version: "0.1.0"},
		nil,
	)

	mcpsdk.AddTool[ListTemplatesInput, ListTemplatesOutput](mcpServer,
		&mcpsdk.Tool{
			Name:        "sandbox_list_templates",
			Description: "List available SandboxTemplate names that can be used with other sandbox tools",
		},
		s.handleListTemplates,
	)
	mcpsdk.AddTool[RunInput, RunOutput](mcpServer,
		&mcpsdk.Tool{
			Name:        "sandbox_run",
			Description: "Execute a shell command in an isolated sandbox. The sandbox is created automatically on first use and persists for the duration of the session.",
		},
		s.handleRun,
	)
	mcpsdk.AddTool[WriteFileInput, WriteFileOutput](mcpServer,
		&mcpsdk.Tool{
			Name:        "sandbox_write_file",
			Description: "Write a UTF-8 text file into the sandbox filesystem",
		},
		s.handleWriteFile,
	)
	mcpsdk.AddTool[ReadFileInput, ReadFileOutput](mcpServer,
		&mcpsdk.Tool{
			Name:        "sandbox_read_file",
			Description: "Read the contents of a file from the sandbox filesystem",
		},
		s.handleReadFile,
	)
	mcpsdk.AddTool[ListFilesInput, ListFilesOutput](mcpServer,
		&mcpsdk.Tool{
			Name:        "sandbox_list_files",
			Description: "List the contents of a directory in the sandbox filesystem",
		},
		s.handleListFiles,
	)
	mcpsdk.AddTool[FileExistsInput, FileExistsOutput](mcpServer,
		&mcpsdk.Tool{
			Name:        "sandbox_file_exists",
			Description: "Check whether a file or directory exists in the sandbox filesystem",
		},
		s.handleFileExists,
	)

	s.httpHandler = mcpsdk.NewStreamableHTTPHandler(
		func(*http.Request) *mcpsdk.Server { return mcpServer },
		nil,
	)

	return s
}

// ServeHTTP implements http.Handler. It intercepts DELETE requests to eagerly
// clean up sandboxes when the MCP client terminates the session.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodDelete {
		if id := r.Header.Get("Mcp-Session-Id"); id != "" {
			go s.store.DeleteSession(context.Background(), id)
		}
	}
	s.httpHandler.ServeHTTP(w, r)
}
