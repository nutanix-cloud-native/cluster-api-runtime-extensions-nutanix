package envtest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func ExternalCRDDirectoryPaths() []string {
	_, filename, _, _ := runtime.Caller(0)
	repoRoot, _ := filepath.Abs(filepath.Join(filepath.Dir(filename), "..", "..", ".."))

	return []string{
		// CAPI v1.14 moved core CRDs from config/crd/bases to core/config/crd/bases.
		filepath.Join(
			getModulePath("", "sigs.k8s.io/cluster-api"),
			"core",
			"config",
			"crd",
			"bases",
		),
		filepath.Join(
			getModulePath("", "sigs.k8s.io/cluster-api"),
			"controlplane",
			"kubeadm",
			"config",
			"crd",
			"bases",
		),
		filepath.Join(
			getModulePath("", "sigs.k8s.io/cluster-api"),
			"bootstrap",
			"kubeadm",
			"config",
			"crd",
			"bases",
		),
		filepath.Join(
			getModulePath(
				filepath.Join(repoRoot, "hack", "third-party", "caaph"),
				"sigs.k8s.io/cluster-api-addon-provider-helm",
			),
			"config",
			"crd",
			"bases",
		),
	}
}

func getModulePath(moduleDir, moduleName string) string {
	cmd := exec.Command("go", "list", "-m", "-f", "{{ .Dir }}", moduleName)
	if moduleDir != "" {
		cmd.Dir = moduleDir
		cmd.Env = append(os.Environ(), "GOWORK=off")
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		// We include the combined output because the error is usually
		// an exit code, which does not explain why the command failed.
		panic(
			fmt.Sprintf("cmd.Dir=%q, cmd.Env=%q, cmd.Args=%q, err=%q, output=%q",
				cmd.Dir,
				cmd.Env,
				cmd.Args,
				err,
				out),
		)
	}
	return strings.TrimSpace(string(out))
}
