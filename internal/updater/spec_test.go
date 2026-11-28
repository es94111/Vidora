package updater

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/es94111/vidora/internal/updateauth"
)

type crossFixture struct {
	Split       [][]string                `json:"split"`
	Canonical   []string                  `json:"canonical"`
	Endpoints   map[string]map[string]any `json:"endpoints"`
	Fingerprint string                    `json:"fingerprint"`
	Preserve    map[string]any            `json:"preserve"`
	Spec        map[string]any            `json:"spec"`
	Version     any                       `json:"version"`
	Platform    string                    `json:"platform"`
}

func loadCrossFixture(t *testing.T) (crossFixture, map[string]any, map[string]any) {
	t.Helper()
	raw, err := os.ReadFile("testdata/cross.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture crossFixture
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	if err := decoder.Decode(&fixture); err != nil {
		t.Fatal(err)
	}
	return fixture, crossContainer(), crossImage()
}

func crossContainer() map[string]any {
	container := map[string]any{
		"Id": "a" + strings.Repeat("a", 63), "Name": "/vidora", "Image": "sha256:" + strings.Repeat("b", 64),
		"Config": map[string]any{
			"Image":      "es94111/vidora:latest",
			"Env":        []any{"VIDORA_DATA_DIR=/data", "VIDORA_VERSION=1.2.3", "KEEP=yes"},
			"Entrypoint": []any{"/app/vidora"}, "Cmd": []any{},
			"Labels":      map[string]any{"org.opencontainers.image.version": "1.2.3", "x": "y"},
			"Volumes":     map[string]any{"/data": map[string]any{}, "/cache": map[string]any{}},
			"StopTimeout": json.Number("20"), "Healthcheck": map[string]any{"Test": []any{"CMD", "true"}},
		},
		"HostConfig": map[string]any{
			"NetworkMode": "bridge", "RestartPolicy": map[string]any{"Name": "unless-stopped"},
			"Binds": []any{"/srv/cache:/cache:ro"}, "Tmpfs": map[string]any{"/tmp": ""}, "AutoRemove": false,
		},
		"Mounts": []any{
			map[string]any{"Type": "bind", "Source": "/srv/data", "Destination": "/data", "RW": true, "Propagation": "rprivate"},
			map[string]any{"Type": "volume", "Name": "cachevol", "Destination": "/cache", "RW": false},
			map[string]any{"Type": "tmpfs", "Destination": "/tmp", "RW": true},
		},
		"NetworkSettings": map[string]any{"Networks": map[string]any{"bridge": map[string]any{
			"IPAMConfig": map[string]any{"IPv4Address": "172.18.0.5"},
			"Aliases":    []any{strings.Repeat("a", 64), strings.Repeat("a", 12), "vidora"},
			"NetworkID":  "bridge",
		}}},
		"State": map[string]any{"Running": true, "Status": "running", "Health": map[string]any{"Status": "healthy"},
			"Restarting": false, "Paused": false, "Dead": false},
	}
	return container
}

func crossImage() map[string]any {
	return map[string]any{
		"Id": "sha256:" + strings.Repeat("c", 64), "Os": "linux", "Architecture": "amd64", "Variant": "",
		"Config":   map[string]any{"Env": []any{"VIDORA_VERSION=2.0.0"}, "Labels": map[string]any{}},
		"RepoTags": []any{"es94111/vidora:latest"}, "RepoDigests": []any{},
	}
}

func TestCrossLanguagePureFunctions(t *testing.T) {
	fixture, container, image := loadCrossFixture(t)
	images := []string{"es94111/vidora:latest", "localhost:5000/a/b:v1.2", "docker.io/library/x:tag"}
	for index, input := range images {
		repository, tag, err := SplitImage(input)
		if err != nil {
			t.Fatalf("SplitImage(%q): %v", input, err)
		}
		expected := fixture.Split[index]
		if repository != expected[0] || tag != expected[1] {
			t.Errorf("SplitImage(%q) = %q, %q; want %v", input, repository, tag, expected)
		}
	}
	canonicalInputs := []string{"es94111/vidora", "docker.io/es94111/vidora", "index.docker.io/library/x", "localhost:5000/a/b"}
	for index, input := range canonicalInputs {
		if actual := CanonicalRepository(input); actual != fixture.Canonical[index] {
			t.Errorf("CanonicalRepository(%q) = %q; want %q", input, actual, fixture.Canonical[index])
		}
	}
	endpoints, err := NetworkEndpoints(container)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(endpoints, fixture.Endpoints) {
		t.Errorf("endpoints = %#v; want %#v", endpoints, fixture.Endpoints)
	}
	fingerprint, err := TargetFingerprint(container)
	if err != nil {
		t.Fatal(err)
	}
	if fingerprint != fixture.Fingerprint {
		t.Errorf("fingerprint = %q; want %q", fingerprint, fixture.Fingerprint)
	}
	hostConfig := deepCopy(container["HostConfig"]).(map[string]any)
	if err := PreserveMounts(container, hostConfig); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(hostConfig, fixture.Preserve) {
		t.Errorf("preserve = %#v; want %#v", hostConfig, fixture.Preserve)
	}
	specification, err := ReplacementSpecification(container, asString(image["Id"]), "11111111-2222-4333-8444-555555555555", image)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(specification, fixture.Spec) {
		t.Errorf("spec = %#v; want %#v", specification, fixture.Spec)
	}
	if actual := ImageVersion(image); actual != fixture.Version {
		t.Errorf("version = %#v; want %#v", actual, fixture.Version)
	}
	platform, err := ImagePlatform(image)
	if err != nil || platform != fixture.Platform {
		t.Errorf("platform = %q, %v; want %q", platform, err, fixture.Platform)
	}
}

func TestPosixNormpathPreservesDoubleSlash(t *testing.T) {
	cases := map[string]string{
		"":            ".",
		"/":           "/",
		"//":          "//",
		"///":         "/",
		"//data":      "//data",
		"//data/../x": "//x",
		"/data/./x":   "/data/x",
		"/data/../x":  "/x",
		"relative/..": ".",
		"../a":        "../a",
	}
	for input, expected := range cases {
		if actual := posixNormpath(input); actual != expected {
			t.Errorf("posixNormpath(%q) = %q; want %q", input, actual, expected)
		}
	}
}

func TestSplitImageRejects(t *testing.T) {
	for _, input := range []string{"", "repo", "repo@sha256:" + strings.Repeat("a", 64), "UPPER:tag", ":tag", "repo:", "repo:tag:extra", "localhost:0/repo:tag", "localhost:70000/repo:tag", strings.Repeat("a", 256) + ":tag"} {
		if _, _, err := SplitImage(input); err == nil {
			t.Errorf("SplitImage(%q) accepted", input)
		}
	}
}

func TestPreserveMountsRejects(t *testing.T) {
	base := func() map[string]any { return crossContainer() }
	cases := []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"data directory is root", func(container map[string]any) { asMap(container["Config"])["Env"] = []any{"VIDORA_DATA_DIR=/"} }},
		{"data directory is relative", func(container map[string]any) { asMap(container["Config"])["Env"] = []any{"VIDORA_DATA_DIR=data"} }},
		{"no covering mount", func(container map[string]any) { container["Mounts"] = []any{} }},
		{"read only mount", func(container map[string]any) { asMap(asList(container["Mounts"])[0])["RW"] = false }},
		{"unsupported mount", func(container map[string]any) { asMap(asList(container["Mounts"])[0])["Type"] = "npipe" }},
		{"volume without name", func(container map[string]any) {
			asMap(asList(container["Mounts"])[1])["Name"] = ""
		}},
		{"tmpfs not preserved", func(container map[string]any) {
			delete(asMap(container["HostConfig"]), "Tmpfs")
		}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			container := base()
			test.mutate(container)
			if err := PreserveMounts(container, deepCopy(asMap(container["HostConfig"])).(map[string]any)); err == nil {
				t.Fatal("expected SafeFailure")
			}
		})
	}
}

func TestReplacementSpecificationRejects(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"auto remove", func(container map[string]any) { asMap(container["HostConfig"])["AutoRemove"] = true }},
		{"namespace", func(container map[string]any) { asMap(container["HostConfig"])["PidMode"] = "container:other" }},
		{"swarm label", func(container map[string]any) {
			asMap(asMap(container["Config"])["Labels"])["com.docker.swarm.task"] = "x"
		}},
		{"no healthcheck", func(container map[string]any) { delete(asMap(container["Config"]), "Healthcheck") }},
		{"disabled healthcheck", func(container map[string]any) {
			asMap(asMap(container["Config"])["Healthcheck"])["Test"] = []any{"NONE"}
		}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			container := crossContainer()
			test.mutate(container)
			if _, err := ReplacementSpecification(container, "sha256:"+strings.Repeat("b", 64), "op", nil); err == nil {
				t.Fatal("expected SafeFailure")
			}
		})
	}
}

func TestImageMetadata(t *testing.T) {
	image := map[string]any{"Os": "linux", "Architecture": "arm64", "Variant": "v8", "Config": map[string]any{}}
	platform, err := ImagePlatform(image)
	if err != nil || platform != "linux/arm64/v8" {
		t.Fatalf("platform = %q, %v", platform, err)
	}
	if version := ImageVersion(image); version != nil {
		t.Fatalf("version = %#v", version)
	}
	image["Os"] = "windows"
	if _, err := ImagePlatform(image); err == nil {
		t.Fatal("expected platform failure")
	}
	image["Os"] = "linux"
	image["Variant"] = 1
	if _, err := ImagePlatform(image); err == nil {
		t.Fatal("expected variant failure")
	}
}

func TestSettingsValidate(t *testing.T) {
	valid := Settings{Token: strings.Repeat("t", 32), Host: "127.0.0.1", Port: 8080,
		Target: "vidora", Image: "es94111/vidora:latest", StateDir: "/state", DockerSocket: "/var/run/docker.sock"}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*Settings){
		"token":  func(s *Settings) { s.Token = "short" },
		"port":   func(s *Settings) { s.Port = 0 },
		"target": func(s *Settings) { s.Target = "-bad" },
		"image":  func(s *Settings) { s.Image = "repo" },
		"host":   func(s *Settings) { s.Host = "" },
		"state":  func(s *Settings) { s.StateDir = "relative" },
		"socket": func(s *Settings) { s.DockerSocket = "relative" },
	} {
		settings := valid
		mutate(&settings)
		if err := settings.Validate(); err == nil {
			t.Errorf("%s: expected validation failure", name)
		}
	}
}

func TestFromLookupDistinguishesEmptyFromUnset(t *testing.T) {
	base := map[string]string{
		"VIDORA_UPDATER_TOKEN": strings.Repeat("a", 32),
		"VIDORA_UPDATE_IMAGE":  "es94111/vidora:latest",
	}
	lookup := func(values map[string]string) func(string) (string, bool) {
		return func(name string) (string, bool) {
			value, present := values[name]
			return value, present
		}
	}
	settings, err := fromLookup(lookup(base), updateauth.ReadToken)
	if err != nil {
		t.Fatalf("defaults: %v", err)
	}
	if settings.Host != "0.0.0.0" || settings.Port != 8080 || settings.Target != "vidora" {
		t.Fatalf("unexpected defaults: %+v", settings)
	}
	emptyImage := map[string]string{"VIDORA_UPDATER_TOKEN": strings.Repeat("a", 32),
		"VIDORA_UPDATE_IMAGE": ""}
	if _, err := fromLookup(lookup(emptyImage), updateauth.ReadToken); err == nil {
		t.Fatal("explicitly empty image must not fall back to the default")
	}
	emptyHost := map[string]string{"VIDORA_UPDATER_TOKEN": strings.Repeat("a", 32),
		"VIDORA_UPDATE_IMAGE": "es94111/vidora:latest", "VIDORA_UPDATER_HOST": ""}
	if _, err := fromLookup(lookup(emptyHost), updateauth.ReadToken); err == nil {
		t.Fatal("explicitly empty host must be rejected")
	}
	emptyPort := map[string]string{"VIDORA_UPDATER_TOKEN": strings.Repeat("a", 32),
		"VIDORA_UPDATER_PORT": ""}
	if _, err := fromLookup(lookup(emptyPort), updateauth.ReadToken); err == nil {
		t.Fatal("explicitly empty port must be rejected")
	}
}

func TestTargetFingerprintIgnoresReportedMountOrder(t *testing.T) {
	container := crossContainer()
	before, err := TargetFingerprint(container)
	if err != nil {
		t.Fatal(err)
	}
	mounts := asList(container["Mounts"])
	mounts[0], mounts[1] = mounts[1], mounts[0]
	reordered, err := TargetFingerprint(container)
	if err != nil || reordered != before {
		t.Fatalf("mount order changed the fingerprint: %v", err)
	}
	asMap(mounts[0])["RW"] = true
	changed, err := TargetFingerprint(container)
	if err != nil || changed == before {
		t.Fatalf("mount permissions did not change the fingerprint: %v", err)
	}
}

// TestPrimaryNetwork pins the create-payload network resolution shared with
// upgrade.sh: NetworkMode may name the network ("default" maps to "bridge")
// or carry its ID; an unresolvable mode is only safe with exactly one attached
// network and is refused (never guessed) with more.
func TestPrimaryNetwork(t *testing.T) {
	container := crossContainer()
	networks := asMap(asMap(container["NetworkSettings"])["Networks"])
	networks["beta"] = map[string]any{"NetworkID": "net-beta"}
	endpoints, err := NetworkEndpoints(container)
	if err != nil {
		t.Fatal(err)
	}
	for _, testCase := range []struct {
		mode    string
		want    string
		wantErr bool
	}{
		{mode: "bridge", want: "bridge"},     // name form
		{mode: "net-beta", want: "beta"},     // network-ID form resolves via NetworkID
		{mode: "beta", want: "beta"},         // second network by name
		{mode: "default", want: "bridge"},    // default maps to bridge when attached
		{mode: "net-unknown", wantErr: true}, // unresolvable + multi-network: refuse, don't guess
		{mode: "", wantErr: true},
	} {
		asMap(container["HostConfig"])["NetworkMode"] = testCase.mode
		got, err := PrimaryNetwork(container, endpoints)
		if testCase.wantErr {
			if err == nil {
				t.Errorf("PrimaryNetwork(mode %q) = %q, want refusal", testCase.mode, got)
			}
			continue
		}
		if err != nil || got != testCase.want {
			t.Errorf("PrimaryNetwork(mode %q) = %q, %v; want %q", testCase.mode, got, err, testCase.want)
		}
	}
	// A single attached network is the only safe fallback for an unresolvable
	// mode; no attached network (host/none) resolves to empty.
	single := map[string]map[string]any{"beta": endpoints["beta"]}
	asMap(container["HostConfig"])["NetworkMode"] = "net-unknown"
	if got, err := PrimaryNetwork(container, single); err != nil || got != "beta" {
		t.Fatalf("single-network fallback = %q, %v; want beta", got, err)
	}
	if got, err := PrimaryNetwork(container, map[string]map[string]any{}); err != nil || got != "" {
		t.Fatalf("empty endpoints = %q, %v; want empty", got, err)
	}
}
