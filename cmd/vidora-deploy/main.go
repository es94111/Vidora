// Command vidora-deploy is the blue-green deployment controller (plan PR-07).
// It owns the durable deployment transaction: one lock, one journal, and a
// reconcile that rebuilds the true active colour from the journal, Docker and
// the HAProxy runtime. Phase 2 (PR-08) drives the actual switch through the
// same core.
//
//	vidora-deploy status     # read-only picture + classification
//	vidora-deploy reconcile  # alias of status (both are read-only)
//	vidora-deploy recover    # apply the deterministic repair, idempotent
//	vidora-deploy resume     # continue an interrupted transaction to its end
//	vidora-deploy check IMG  # compatibility gate for an image, no data touched
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/es94111/vidora/internal/compat"
	"github.com/es94111/vidora/internal/deploy"
)

func main() {
	settings := deploy.DefaultSettings(strings.TrimSpace(os.Getenv("VIDORA_DEPLOY_STATE_DIR")))
	if settings.StateDir == "" {
		settings.StateDir = "/state"
	}
	engine := deploy.NewDockerEngine(envOr("VIDORA_DOCKER_SOCKET", "/var/run/docker.sock"))
	edge := deploy.NewEdgeSocket(
		envOr("VIDORA_HAPROXY_SOCKET", "/var/lib/haproxy/haproxy.sock"), settings.Backend)
	controller := deploy.New(settings, engine, edge)
	stager := &deploy.DockerStager{Engine: engine}
	hooks := deploy.Hooks{Webhook: strings.TrimSpace(os.Getenv("VIDORA_DEPLOY_WEBHOOK"))}

	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "status", "reconcile":
		report, err := controller.Reconcile()
		if err != nil {
			fatal(err)
		}
		fmt.Print(report.Render())
	case "recover":
		report, err := controller.Recover(stager)
		if err != nil {
			fmt.Print(report.Render())
			fatal(err)
		}
		fmt.Print(report.Render())
	case "resume":
		journal, err := controller.Resume(stager, hooks)
		if journal != nil {
			fmt.Printf("交易 %s 結束於 %s（%s → %s）\n",
				journal.TxnID, journal.Phase, journal.From, journal.To)
		}
		if err != nil {
			fatal(err)
		}
	case "check":
		if len(os.Args) < 3 {
			usage()
		}
		runCheck(controller, os.Args[2])
	default:
		usage()
	}
}

// runCheck applies the compatibility gate to one target image. The verdict is
// printed as JSON so schedules can branch on it; no data is touched.
func runCheck(controller *deploy.Controller, image string) {
	currentImage := os.Getenv("VIDORA_CURRENT_IMAGE")
	if currentImage == "" {
		fmt.Fprintln(os.Stderr, "vidora-deploy check 需要 VIDORA_CURRENT_IMAGE（現役映像）")
		os.Exit(2)
	}
	current, err := deploy.LoadManifest(controller.Engine, currentImage)
	if err != nil {
		fatal(fmt.Errorf("讀不到現役 manifest：%w", err))
	}
	target, err := deploy.LoadManifest(controller.Engine, image)
	verdict := deploy.Check(current, targetOrMissing(target, err))
	encoded, _ := json.Marshal(map[string]any{
		"ok": verdict.OK, "note": verdict.Note, "image": image,
	})
	fmt.Println(string(encoded))
	if !verdict.OK {
		os.Exit(1)
	}
}

// targetOrMissing turns a missing manifest into a refused check.
func targetOrMissing(target *compat.Manifest, err error) *compat.Manifest {
	if err != nil {
		return nil
	}
	return target
}

func envOr(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func usage() {
	fmt.Fprintln(os.Stderr, "用法：vidora-deploy status|recover|resume|check <image>")
	os.Exit(2)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "vidora-deploy:", err)
	os.Exit(1)
}
