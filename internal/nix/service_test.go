package nix

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	apperrors "gitlab.com/TECHNOFAB/nixtest/internal/errors"
)

func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	defer os.Exit(0)

	args := os.Args
	for len(args) > 0 && args[0] != "--" {
		args = args[1:]
	}
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "No command after --")
		os.Exit(1)
	}
	args = args[1:]

	cmd, params := args[0], args[1:]

	switch cmd {
	case "nix":
		if len(params) > 0 && params[0] == "build" {
			mockOutput := os.Getenv("MOCK_NIX_BUILD_OUTPUT")
			mockError := os.Getenv("MOCK_NIX_BUILD_ERROR")
			mockExitCode := os.Getenv("MOCK_NIX_BUILD_EXIT_CODE")

			if mockError != "" {
				fmt.Fprintln(os.Stderr, mockError)
			}
			if mockExitCode != "" && mockExitCode != "0" {
				os.Exit(1) // simplified exit for helper
			}
			if mockError == "" && (mockExitCode == "" || mockExitCode == "0") {
				fmt.Fprintln(os.Stdout, mockOutput)
			}
		}
	case "bash", "env":
		var scriptPath string
		var outDir string
		if cmd == "env" {
			for i := 0; i < len(params); i++ {
				if strings.HasPrefix(params[i], "out=") {
					outDir = strings.TrimPrefix(params[i], "out=")
				} else if params[i] == "bash" && i+1 < len(params) {
					scriptPath = params[i+1]
					break
				}
			}
		} else {
			scriptPath = params[0]
			outDir = os.Getenv("out")
		}
		if outDir == "" {
			fmt.Fprintln(os.Stderr, "mocked script: out env var not set")
			os.Exit(4)
		}
		if info, err := os.Stat(outDir); err != nil || !info.IsDir() {
			fmt.Fprintf(os.Stderr, "mocked script: outDir %s is not a valid directory: %v\n", outDir, err)
			os.Exit(4)
		}
		if _, err := os.Stat(scriptPath); err != nil && !os.IsNotExist(err) {
			fmt.Fprintf(os.Stderr, "mocked script: script path %s could not be statted: %v\n", scriptPath, err)
			os.Exit(3)
		}
		if os.Getenv("MOCK_SCRIPT_WRITE_OUT") == "1" {
			if err := os.WriteFile(filepath.Join(outDir, "artifact.txt"), []byte("hello output"), 0644); err != nil {
				fmt.Fprintf(os.Stderr, "mocked script: failed to write output file: %v\n", err)
				os.Exit(4)
			}
		}
		fmt.Fprint(os.Stdout, os.Getenv("MOCK_SCRIPT_STDOUT"))
		fmt.Fprint(os.Stderr, os.Getenv("MOCK_SCRIPT_STDERR"))
		if code := os.Getenv("MOCK_SCRIPT_EXIT_CODE"); code != "" && code != "0" {
			os.Exit(5) // custom exit for script failure
		}
	default:
		fmt.Fprintf(os.Stderr, "mocked command: unknown command %s\n", cmd)
		os.Exit(126)
	}
}

// mockExecCommand configures the DefaultService to use the test helper
func mockExecCommandForService(service *DefaultService) {
	service.commandExecutor = func(command string, args ...string) *exec.Cmd {
		cs := []string{"-test.run=TestHelperProcess", "--", command}
		cs = append(cs, args...)
		cmd := exec.Command(os.Args[0], cs...)
		cmd.Env = []string{"GO_WANT_HELPER_PROCESS=1"}
		cmd.Env = append(cmd.Env, os.Environ()...)
		return cmd
	}
}

func TestDefaultService_BuildDerivation(t *testing.T) {
	service := NewDefaultService()
	mockExecCommandForService(service) // configure service to use helper

	tests := []struct {
		name               string
		derivation         string
		mockOutput         string
		mockError          string
		mockExitCode       string
		wantPath           string
		wantErr            bool
		wantErrType        any
		wantErrMsgContains string
	}{
		{"Success", "some.drv#attr", "/nix/store/mock-path", "", "0", "/nix/store/mock-path", false, nil, ""},
		{
			"Nix command error", "error.drv#attr", "", "nix error details", "1", "", true,
			(*apperrors.NixBuildError)(nil), "nix error details",
		},
		{
			"Nix command success but no output path", "empty.drv#attr", "", "", "0", "", true,
			(*apperrors.NixNoOutputPathError)(nil), "produced no output path",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			os.Setenv("MOCK_NIX_BUILD_OUTPUT", tt.mockOutput)
			os.Setenv("MOCK_NIX_BUILD_ERROR", tt.mockError)
			os.Setenv("MOCK_NIX_BUILD_EXIT_CODE", tt.mockExitCode)
			defer func() {
				os.Unsetenv("MOCK_NIX_BUILD_OUTPUT")
				os.Unsetenv("MOCK_NIX_BUILD_ERROR")
				os.Unsetenv("MOCK_NIX_BUILD_EXIT_CODE")
			}()

			gotPath, err := service.BuildDerivation(tt.derivation)

			if (err != nil) != tt.wantErr {
				t.Fatalf("BuildDerivation() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				if tt.wantErrType != nil && !errors.As(err, &tt.wantErrType) {
					t.Errorf("BuildDerivation() error type = %T, want %T", err, tt.wantErrType)
				}
				if tt.wantErrMsgContains != "" && !strings.Contains(err.Error(), tt.wantErrMsgContains) {
					t.Errorf("BuildDerivation() error = %q, want error containing %q", err.Error(), tt.wantErrMsgContains)
				}
			}
			if !tt.wantErr && gotPath != tt.wantPath {
				t.Errorf("BuildDerivation() gotPath = %v, want %v", gotPath, tt.wantPath)
			}
		})
	}
}

func TestDefaultService_BuildAndParseJSON(t *testing.T) {
	service := NewDefaultService()
	mockExecCommandForService(service)

	tempDir := t.TempDir()
	mockDrvOutputPath := filepath.Join(tempDir, "drv_output.json")

	tests := []struct {
		name               string
		derivation         string
		mockBuildOutput    string
		mockJSONContent    string
		mockBuildError     string
		mockBuildExitCode  string
		want               any
		wantErr            bool
		wantErrType        any
		wantErrMsgContains string
	}{
		{
			"Success", "some.drv#json", mockDrvOutputPath, `{"key": "value"}`, "", "0",
			map[string]any{"key": "value"}, false, nil, "",
		},
		{
			"BuildDerivation fails", "error.drv#json", "", "", "nix build error", "1",
			nil, true, (*apperrors.NixBuildError)(nil), "nix build error",
		},
		{
			"ReadFile fails", "readfail.drv#json", "/nonexistent/path/output.json", "", "", "0",
			nil, true, (*apperrors.FileReadError)(nil), "failed to read file",
		},
		{
			"Unmarshal fails", "badjson.drv#json", mockDrvOutputPath, `{"key": "value"`, "", "0",
			nil, true, (*apperrors.JSONUnmarshalError)(nil), "failed to unmarshal JSON",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			os.Setenv("MOCK_NIX_BUILD_OUTPUT", tt.mockBuildOutput)
			os.Setenv("MOCK_NIX_BUILD_ERROR", tt.mockBuildError)
			os.Setenv("MOCK_NIX_BUILD_EXIT_CODE", tt.mockBuildExitCode)

			if tt.mockJSONContent != "" && tt.mockBuildOutput == mockDrvOutputPath {
				if err := os.WriteFile(mockDrvOutputPath, []byte(tt.mockJSONContent), 0644); err != nil {
					t.Fatalf("Failed to write mock JSON content: %v", err)
				}
				defer os.Remove(mockDrvOutputPath)
			}

			got, err := service.BuildAndParseJSON(tt.derivation)

			if (err != nil) != tt.wantErr {
				t.Fatalf("BuildAndParseJSON() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				if tt.wantErrType != nil && !errors.As(err, &tt.wantErrType) {
					t.Errorf("BuildAndParseJSON() error type = %T, want %T", err, tt.wantErrType)
				}
				if tt.wantErrMsgContains != "" && !strings.Contains(err.Error(), tt.wantErrMsgContains) {
					t.Errorf("BuildAndParseJSON() error = %q, want error containing %q", err.Error(), tt.wantErrMsgContains)
				}
			}
			if !tt.wantErr && !jsonDeepEqual(got, tt.want) {
				t.Errorf("BuildAndParseJSON() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func jsonDeepEqual(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	jsonA, _ := json.Marshal(a)
	jsonB, _ := json.Marshal(b)
	return string(jsonA) == string(jsonB)
}

func TestSanitizeTestName(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"simple", "test-vm", "test-vm"},
		{"spaces and slashes", "my/test with spaces!", "my-test-with-spaces"},
		{"only special chars", "///!@#", "test"},
		{"empty", "", "test"},
		{"underscores preserved", "my_test_1", "my_test_1"},
		{"long name truncated", strings.Repeat("a", 60), strings.Repeat("a", 50)},
		{"long name trailing hyphen trimmed", strings.Repeat("a", 49) + "-b", strings.Repeat("a", 49)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sanitizeTestName(tt.in); got != tt.want {
				t.Errorf("sanitizeTestName(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestDefaultService_BuildAndRunScript(t *testing.T) {
	service := NewDefaultService()
	mockExecCommandForService(service)

	tempDir := t.TempDir()
	mockScriptPath := filepath.Join(tempDir, "mock_script.sh")
	if err := os.WriteFile(mockScriptPath, []byte("#!/bin/bash\necho hello"), 0755); err != nil {
		t.Fatalf("Failed to create dummy mock script: %v", err)
	}

	tests := []struct {
		name                 string
		derivation           string
		testName             string
		impureEnv            bool
		mockBuildDrvOutput   string
		mockBuildDrvError    string
		mockBuildDrvExitCode string
		mockScriptStdout     string
		mockScriptStderr     string
		mockScriptExitCode   string
		mockWriteOut         string
		wantExitCode         int
		wantStdout           string
		wantStderr           string
		wantOutputDir        bool
		wantErr              bool
		wantErrType          any
		wantErrMsgContains   string
	}{
		{
			"Success without output", "script.drv#sh", "test-pure", false, mockScriptPath, "", "0",
			"Hello", "ErrOut", "0", "",
			0, "Hello", "ErrOut", false, false, nil, "",
		},
		{
			"Success impure without output", "script.drv#sh", "test-impure", true, mockScriptPath, "", "0",
			"Hello", "ErrOut", "0", "",
			0, "Hello", "ErrOut", false, false, nil, "",
		},
		{
			"Success pure with output", "script.drv#sh", "test/pure out", false, mockScriptPath, "", "0",
			"Hello", "", "0", "1",
			0, "Hello", "", true, false, nil, "",
		},
		{
			"Success impure with output", "script.drv#sh", "test-impure-out", true, mockScriptPath, "", "0",
			"Hello", "", "0", "1",
			0, "Hello", "", true, false, nil, "",
		},
		{
			"Script fails (non-zero exit) without output", "fail.drv#sh", "test-fail", false, mockScriptPath, "", "0",
			"Out", "Err", "custom", "", // helper uses 5 for script failure
			5, "Out", "Err", false, false, nil, "", // error is nil, non-zero exit code
		},
		{
			"Script fails (non-zero exit) with output", "fail.drv#sh", "test-fail-out", false, mockScriptPath, "", "0",
			"Out", "Err", "custom", "1",
			5, "Out", "Err", true, false, nil, "",
		},
		{
			"BuildDerivation fails", "buildfail.drv#sh", "test-buildfail", false, "", "nix error", "1",
			"", "", "", "",
			-1, "", "", false, true, (*apperrors.NixBuildError)(nil), "nix error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			os.Setenv("MOCK_NIX_BUILD_OUTPUT", tt.mockBuildDrvOutput)
			os.Setenv("MOCK_NIX_BUILD_ERROR", tt.mockBuildDrvError)
			os.Setenv("MOCK_NIX_BUILD_EXIT_CODE", tt.mockBuildDrvExitCode)
			os.Setenv("MOCK_SCRIPT_STDOUT", tt.mockScriptStdout)
			os.Setenv("MOCK_SCRIPT_STDERR", tt.mockScriptStderr)
			os.Setenv("MOCK_SCRIPT_EXIT_CODE", tt.mockScriptExitCode)
			os.Setenv("MOCK_SCRIPT_WRITE_OUT", tt.mockWriteOut)
			defer func() {
				os.Unsetenv("MOCK_NIX_BUILD_OUTPUT")
				os.Unsetenv("MOCK_NIX_BUILD_ERROR")
				os.Unsetenv("MOCK_NIX_BUILD_EXIT_CODE")
				os.Unsetenv("MOCK_SCRIPT_STDOUT")
				os.Unsetenv("MOCK_SCRIPT_STDERR")
				os.Unsetenv("MOCK_SCRIPT_EXIT_CODE")
				os.Unsetenv("MOCK_SCRIPT_WRITE_OUT")
			}()

			res, err := service.BuildAndRunScript(tt.derivation, tt.testName, tt.impureEnv)
			if res.OutputDir != "" {
				defer os.RemoveAll(res.OutputDir)
			}

			if (err != nil) != tt.wantErr {
				t.Fatalf("BuildAndRunScript() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				if tt.wantErrType != nil && !errors.As(err, &tt.wantErrType) {
					t.Errorf("BuildAndRunScript() error type = %T, want %T", err, tt.wantErrType)
				}
				if tt.wantErrMsgContains != "" && !strings.Contains(err.Error(), tt.wantErrMsgContains) {
					t.Errorf("BuildAndRunScript() error = %q, want error containing %q", err.Error(), tt.wantErrMsgContains)
				}
			} else {
				if res.ExitCode != tt.wantExitCode {
					t.Errorf("BuildAndRunScript() exitCode = %v, want %v", res.ExitCode, tt.wantExitCode)
				}
				if res.Stdout != tt.wantStdout {
					t.Errorf("BuildAndRunScript() stdout = %q, want %q", res.Stdout, tt.wantStdout)
				}
				if res.Stderr != tt.wantStderr {
					t.Errorf("BuildAndRunScript() stderr = %q, want %q", res.Stderr, tt.wantStderr)
				}
				if tt.wantOutputDir {
					if res.OutputDir == "" {
						t.Fatalf("BuildAndRunScript() expected non-empty OutputDir, got empty")
					}
					data, readErr := os.ReadFile(filepath.Join(res.OutputDir, "artifact.txt"))
					if readErr != nil {
						t.Fatalf("Failed to read artifact from OutputDir %s: %v", res.OutputDir, readErr)
					}
					if string(data) != "hello output" {
						t.Errorf("artifact.txt = %q, want %q", string(data), "hello output")
					}
				} else if res.OutputDir != "" {
					t.Errorf("BuildAndRunScript() expected empty OutputDir, got %q", res.OutputDir)
				}
			}
		})
	}
}
