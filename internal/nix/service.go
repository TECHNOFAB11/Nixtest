package nix

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"

	apperrors "gitlab.com/TECHNOFAB/nixtest/internal/errors"
)

var nonAlnumRegex = regexp.MustCompile("[^a-zA-Z0-9_-]+")

func sanitizeTestName(name string) string {
	sanitized := nonAlnumRegex.ReplaceAllString(name, "-")
	sanitized = strings.Trim(sanitized, "-")
	if sanitized == "" {
		return "test"
	}
	if len(sanitized) > 50 {
		sanitized = strings.TrimRight(sanitized[:50], "-")
		if sanitized == "" {
			return "test"
		}
	}
	return sanitized
}

// ScriptResult holds the execution output of a script derivation
type ScriptResult struct {
	ExitCode  int
	Stdout    string
	Stderr    string
	OutputDir string
}

// Service defines operations related to Nix
type Service interface {
	BuildDerivation(derivation string) (string, error)
	BuildAndParseJSON(derivation string) (any, error)
	BuildAndRunScript(derivation string, testName string, impureEnv bool) (ScriptResult, error)
}

type DefaultService struct {
	commandExecutor func(command string, args ...string) *exec.Cmd
}

func NewDefaultService() *DefaultService {
	return &DefaultService{commandExecutor: exec.Command}
}

// BuildDerivation builds a Nix derivation and returns the output path
func (s *DefaultService) BuildDerivation(derivation string) (string, error) {
	cmd := s.commandExecutor(
		"nix",
		"build",
		derivation+"^*",
		"--print-out-paths",
		"--no-link",
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err != nil {
		return "", &apperrors.NixBuildError{Derivation: derivation, Stderr: stderr.String(), Err: err}
	}

	path := strings.TrimSpace(stdout.String())
	if path == "" {
		return "", &apperrors.NixNoOutputPathError{Derivation: derivation, Stderr: stderr.String()}
	}
	return path, nil
}

// BuildAndParseJSON builds a derivation and parses its output file as JSON
func (s *DefaultService) BuildAndParseJSON(derivation string) (any, error) {
	path, err := s.BuildDerivation(derivation)
	if err != nil {
		return nil, err
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, &apperrors.FileReadError{Path: path, Err: err}
	}

	var result any
	err = json.Unmarshal(data, &result)
	if err != nil {
		return nil, &apperrors.JSONUnmarshalError{Source: path, Err: err}
	}

	return result, nil
}

// BuildAndRunScript builds a derivation and runs it as a script
func (s *DefaultService) BuildAndRunScript(derivation string, testName string, impureEnv bool) (ScriptResult, error) {
	res := ScriptResult{ExitCode: -1}
	path, err := s.BuildDerivation(derivation)
	if err != nil {
		return res, err
	}

	// run scripts in a temporary directory
	tempDir, err := os.MkdirTemp("", "nixtest-script-")
	if err != nil {
		return res, &apperrors.ScriptExecutionError{Path: path, Err: fmt.Errorf("failed to create temporary directory: %w", err)}
	}
	defer os.RemoveAll(tempDir)

	outDir, err := os.MkdirTemp("", fmt.Sprintf("nixtest-out-%s-", sanitizeTestName(testName)))
	if err != nil {
		return res, &apperrors.ScriptExecutionError{Path: path, Err: fmt.Errorf("failed to create output directory: %w", err)}
	}

	var cmd *exec.Cmd
	if impureEnv {
		cmd = s.commandExecutor("bash", path)
		if cmd.Env == nil {
			cmd.Env = os.Environ()
		}
		cmd.Env = append(cmd.Env, "out="+outDir)
	} else {
		cmd = s.commandExecutor("env", "-i", "out="+outDir, "bash", path)
	}

	cmd.Dir = tempDir
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf

	if err = cmd.Start(); err != nil {
		_ = os.RemoveAll(outDir)
		return res, &apperrors.ScriptExecutionError{Path: path, Err: err}
	}

	runErr := cmd.Wait()
	stdout := outBuf.String()
	stderr := errBuf.String()

	entries, readErr := os.ReadDir(outDir)
	if readErr != nil || len(entries) == 0 {
		_ = os.RemoveAll(outDir)
		outDir = ""
	}

	res.Stdout = stdout
	res.Stderr = stderr
	res.OutputDir = outDir

	if runErr != nil {
		if exitErr, ok := runErr.(*exec.ExitError); ok {
			res.ExitCode = exitErr.ExitCode()
			return res, nil
		}
		return res, &apperrors.ScriptExecutionError{Path: path, Err: runErr}
	}

	res.ExitCode = 0
	return res, nil
}
