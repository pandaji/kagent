package main

import (
	"context"
	"fmt"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/agent-sandbox/clients/go/sandbox"
)

// --- sandbox_list_templates ---

type ListTemplatesInput struct{}

type TemplateEntry struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
}

type ListTemplatesOutput struct {
	Templates []TemplateEntry `json:"templates"`
}

func (s *Server) handleListTemplates(ctx context.Context, _ *mcpsdk.CallToolRequest, _ ListTemplatesInput) (*mcpsdk.CallToolResult, ListTemplatesOutput, error) {
	list, err := s.k8s.ExtensionsClient.SandboxTemplates(s.cfg.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return toolError("failed to list SandboxTemplates: " + err.Error()), ListTemplatesOutput{}, nil
	}
	entries := make([]TemplateEntry, 0, len(list.Items))
	for _, t := range list.Items {
		entries = append(entries, TemplateEntry{Name: t.Name, Namespace: t.Namespace})
	}
	out := ListTemplatesOutput{Templates: entries}
	return &mcpsdk.CallToolResult{
		Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: fmt.Sprintf("%d template(s) available", len(entries))}},
	}, out, nil
}

// --- sandbox_run ---

type RunInput struct {
	Template string `json:"template" jsonschema:"required,description=SandboxTemplate name to use for this session"`
	Command  string `json:"command"  jsonschema:"required,description=Shell command to execute in the sandbox"`
}

type RunOutput struct {
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	ExitCode int    `json:"exit_code"`
}

func (s *Server) handleRun(ctx context.Context, req *mcpsdk.CallToolRequest, input RunInput) (*mcpsdk.CallToolResult, RunOutput, error) {
	sessionID := req.Session.ID()
	if err := s.validateTemplate(ctx, input.Template); err != nil {
		return toolError(err.Error()), RunOutput{}, nil
	}
	handle, err := s.store.GetOrCreate(ctx, sessionID, input.Template)
	if err != nil {
		return toolError(fmt.Sprintf("sandbox not available: %v", err)), RunOutput{}, nil
	}
	result, err := handle.Run(ctx, input.Command)
	if err != nil {
		return toolError(fmt.Sprintf("sandbox_run failed: %v", err)), RunOutput{}, nil
	}
	out := RunOutput{Stdout: result.Stdout, Stderr: result.Stderr, ExitCode: result.ExitCode}
	text := result.Stdout
	if result.Stderr != "" {
		text += "\nstderr: " + result.Stderr
	}
	return &mcpsdk.CallToolResult{
		Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: text}},
	}, out, nil
}

// --- sandbox_write_file ---

type WriteFileInput struct {
	Template string `json:"template" jsonschema:"required"`
	Path     string `json:"path"     jsonschema:"required,description=Path in the sandbox filesystem"`
	Content  string `json:"content"  jsonschema:"required,description=UTF-8 file content to write"`
}

type WriteFileOutput struct {
	Path string `json:"path"`
}

func (s *Server) handleWriteFile(ctx context.Context, req *mcpsdk.CallToolRequest, input WriteFileInput) (*mcpsdk.CallToolResult, WriteFileOutput, error) {
	sessionID := req.Session.ID()
	if err := s.validateTemplate(ctx, input.Template); err != nil {
		return toolError(err.Error()), WriteFileOutput{}, nil
	}
	handle, err := s.store.GetOrCreate(ctx, sessionID, input.Template)
	if err != nil {
		return toolError(fmt.Sprintf("sandbox not available: %v", err)), WriteFileOutput{}, nil
	}
	if err := handle.Write(ctx, input.Path, []byte(input.Content)); err != nil {
		return toolError(fmt.Sprintf("sandbox_write_file failed: %v", err)), WriteFileOutput{}, nil
	}
	return &mcpsdk.CallToolResult{
		Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: "wrote " + input.Path}},
	}, WriteFileOutput{Path: input.Path}, nil
}

// --- sandbox_read_file ---

type ReadFileInput struct {
	Template string `json:"template" jsonschema:"required"`
	Path     string `json:"path"     jsonschema:"required"`
}

type ReadFileOutput struct {
	Content string `json:"content"`
	Path    string `json:"path"`
}

func (s *Server) handleReadFile(ctx context.Context, req *mcpsdk.CallToolRequest, input ReadFileInput) (*mcpsdk.CallToolResult, ReadFileOutput, error) {
	sessionID := req.Session.ID()
	if err := s.validateTemplate(ctx, input.Template); err != nil {
		return toolError(err.Error()), ReadFileOutput{}, nil
	}
	handle, err := s.store.GetOrCreate(ctx, sessionID, input.Template)
	if err != nil {
		return toolError(fmt.Sprintf("sandbox not available: %v", err)), ReadFileOutput{}, nil
	}
	data, err := handle.Read(ctx, input.Path)
	if err != nil {
		return toolError(fmt.Sprintf("sandbox_read_file failed: %v", err)), ReadFileOutput{}, nil
	}
	out := ReadFileOutput{Content: string(data), Path: input.Path}
	return &mcpsdk.CallToolResult{
		Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: string(data)}},
	}, out, nil
}

// --- sandbox_list_files ---

type ListFilesInput struct {
	Template string `json:"template" jsonschema:"required"`
	Path     string `json:"path"     jsonschema:"required,description=Directory path to list"`
}

type ListFilesOutput struct {
	Entries []sandbox.FileEntry `json:"entries"`
}

func (s *Server) handleListFiles(ctx context.Context, req *mcpsdk.CallToolRequest, input ListFilesInput) (*mcpsdk.CallToolResult, ListFilesOutput, error) {
	sessionID := req.Session.ID()
	if err := s.validateTemplate(ctx, input.Template); err != nil {
		return toolError(err.Error()), ListFilesOutput{}, nil
	}
	handle, err := s.store.GetOrCreate(ctx, sessionID, input.Template)
	if err != nil {
		return toolError(fmt.Sprintf("sandbox not available: %v", err)), ListFilesOutput{}, nil
	}
	entries, err := handle.List(ctx, input.Path)
	if err != nil {
		return toolError(fmt.Sprintf("sandbox_list_files failed: %v", err)), ListFilesOutput{}, nil
	}
	out := ListFilesOutput{Entries: entries}
	return &mcpsdk.CallToolResult{
		Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: fmt.Sprintf("%d entries in %s", len(entries), input.Path)}},
	}, out, nil
}

// --- sandbox_file_exists ---

type FileExistsInput struct {
	Template string `json:"template" jsonschema:"required"`
	Path     string `json:"path"     jsonschema:"required"`
}

type FileExistsOutput struct {
	Exists bool   `json:"exists"`
	Path   string `json:"path"`
}

func (s *Server) handleFileExists(ctx context.Context, req *mcpsdk.CallToolRequest, input FileExistsInput) (*mcpsdk.CallToolResult, FileExistsOutput, error) {
	sessionID := req.Session.ID()
	if err := s.validateTemplate(ctx, input.Template); err != nil {
		return toolError(err.Error()), FileExistsOutput{}, nil
	}
	handle, err := s.store.GetOrCreate(ctx, sessionID, input.Template)
	if err != nil {
		return toolError(fmt.Sprintf("sandbox not available: %v", err)), FileExistsOutput{}, nil
	}
	exists, err := handle.Exists(ctx, input.Path)
	if err != nil {
		return toolError(fmt.Sprintf("sandbox_file_exists failed: %v", err)), FileExistsOutput{}, nil
	}
	out := FileExistsOutput{Exists: exists, Path: input.Path}
	return &mcpsdk.CallToolResult{
		Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: fmt.Sprintf("%v", exists)}},
	}, out, nil
}

// --- helpers ---

func toolError(msg string) *mcpsdk.CallToolResult {
	return &mcpsdk.CallToolResult{
		Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: msg}},
		IsError: true,
	}
}

// validateTemplate checks that the named SandboxTemplate exists in the configured namespace.
func (s *Server) validateTemplate(ctx context.Context, name string) error {
	_, err := s.k8s.ExtensionsClient.SandboxTemplates(s.cfg.Namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return fmt.Errorf("unknown template %q; use sandbox_list_templates to see available templates", name)
		}
		return fmt.Errorf("looking up template %q: %w", name, err)
	}
	return nil
}
