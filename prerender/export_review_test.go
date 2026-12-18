package prerender

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestExportRejectsBackslashTraversalRoute pins that a backslash-separated ".." segment cannot
// escape the export directory. On Windows filepath.Join treats "\" as a separator and cleans
// "a\..\..\evil" to "..\evil", so a route that passes the "/"-only ".." check would write outside
// the output directory.
func TestExportRejectsBackslashTraversalRoute(parseT *testing.T) {
	parseRoot := parseT.TempDir()
	parseOutputDir := filepath.Join(parseRoot, "out")
	if parseErr := os.MkdirAll(parseOutputDir, 0o755); parseErr != nil {
		parseT.Fatal(parseErr)
	}

	for _, parsePath := range []string{`/a\..\..\evil`, `/..\evil`, `/a/b\..\..\..\evil`, "/nul\x00byte"} {
		_, parseErr := Export(parseOutputDir, []Route{{
			Path: parsePath,
			Build: func(Target) (RouteOutput, error) {
				return RouteOutput{HTML: "<html>pwned</html>"}, nil
			},
		}})
		if parseErr == nil {
			parseT.Errorf("route %q was accepted; expected an error", parsePath)
		}
	}

	// Whatever the platform, nothing may be written next to (outside) the output directory.
	parseEntries, parseErr := os.ReadDir(parseRoot)
	if parseErr != nil {
		parseT.Fatal(parseErr)
	}
	for _, parseEntry := range parseEntries {
		if parseEntry.Name() != "out" {
			parseT.Errorf("export wrote %q outside the output directory", parseEntry.Name())
		}
	}
}

// TestExportKeepsEveryOutputInsideOutputDir enumerates awkward but accepted route shapes and
// asserts every emitted file stays under the output directory.
func TestExportKeepsEveryOutputInsideOutputDir(parseT *testing.T) {
	parseOutputDir := parseT.TempDir()
	parseRoutes := []Route{}
	for _, parsePath := range []string{"/", "/a//b", "/a/./b", "/%2e%2e/x", "/..a/b", "/a/", "//double"} {
		parseRoutes = append(parseRoutes, Route{
			Path:            parsePath,
			BootstrapFormat: "json",
			Build: func(Target) (RouteOutput, error) {
				return RouteOutput{HTML: "<html></html>", Bootstrap: []byte("{}")}, nil
			},
		})
	}
	parseSummary, parseErr := Export(parseOutputDir, parseRoutes)
	if parseErr != nil {
		parseT.Fatalf("export: %v", parseErr)
	}
	parseBase := filepath.Clean(parseOutputDir) + string(filepath.Separator)
	for _, parseFile := range append(parseSummary.HTMLFiles, parseSummary.BootstrapFiles...) {
		if !strings.HasPrefix(filepath.Clean(parseFile)+string(filepath.Separator), parseBase) {
			parseT.Errorf("file %q escapes %q", parseFile, parseOutputDir)
		}
	}
}

// TestExportRejectsSymlinkEscape verifies os.OpenRoot containment blocks symlink
// escapes inside outputDir while preserving normal exports and '..' rejection.
func TestExportRejectsSymlinkEscape(t *testing.T) {
	baseDir := t.TempDir()
	outputDir := filepath.Join(baseDir, "out")
	outsideDir := filepath.Join(baseDir, "outside")
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Normal exports and '..' traversal rejection must always run regardless of
	// symlink privileges.
	summary, err := Export(outputDir, []Route{{
		Path: "/safe",
		Build: func(Target) (RouteOutput, error) {
			return RouteOutput{HTML: "<html>safe</html>"}, nil
		},
	}})
	if err != nil {
		t.Fatalf("normal export failed: %v", err)
	}
	if len(summary.HTMLFiles) != 1 {
		t.Fatalf("expected 1 exported HTML file, got %d", len(summary.HTMLFiles))
	}

	if _, err := Export(outputDir, []Route{{
		Path: "/docs/../outside",
		Build: func(Target) (RouteOutput, error) {
			return RouteOutput{HTML: "<html>blocked</html>"}, nil
		},
	}}); err == nil || !strings.Contains(err.Error(), "'..'") {
		t.Fatalf("expected '..' traversal rejection, got %v", err)
	}

	// Verify os.OpenRoot rejects relative '..' writes directly even if
	// normalizeRoutePath were bypassed.
	root, err := os.OpenRoot(outputDir)
	if err != nil {
		t.Fatalf("open root: %v", err)
	}
	defer func() { _ = root.Close() }()
	if err := writeRootFile(root, "../escape/index.html", []byte("<html>blocked</html>")); err == nil {
		t.Fatal("expected os.Root to reject '..' relative path")
	}

	symlinkPath := filepath.Join(outputDir, "escape")
	if err := os.Symlink(outsideDir, symlinkPath); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink creation unavailable without privilege on Windows: %v", err)
		}
		t.Fatalf("create symlink: %v", err)
	}

	_, err = Export(outputDir, []Route{{
		Path: "/escape",
		Build: func(Target) (RouteOutput, error) {
			return RouteOutput{HTML: "<html>escaped</html>"}, nil
		},
	}})
	if err == nil {
		t.Fatal("expected symlink escape to be rejected by os.OpenRoot")
	}
	if _, statErr := os.Stat(filepath.Join(outsideDir, "index.html")); !os.IsNotExist(statErr) {
		t.Fatalf("symlink escape wrote outside outputDir (statErr=%v)", statErr)
	}
}
