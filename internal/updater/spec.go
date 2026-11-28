package updater

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

var configFields = fieldSet(`
Hostname Domainname User AttachStdin AttachStdout AttachStderr ExposedPorts Tty
OpenStdin StdinOnce Env Cmd Healthcheck ArgsEscaped Image Volumes WorkingDir
Entrypoint NetworkDisabled MacAddress Labels StopSignal StopTimeout Shell
`)

var hostConfigFields = fieldSet(`
Binds LogConfig NetworkMode PortBindings RestartPolicy VolumeDriver ConsoleSize
CapAdd CapDrop CgroupnsMode Dns DnsOptions DnsSearch ExtraHosts GroupAdd IpcMode
Cgroup PidMode Privileged PublishAllPorts ReadonlyRootfs SecurityOpt StorageOpt
Tmpfs UTSMode UsernsMode ShmSize Sysctls Runtime Isolation MaskedPaths ReadonlyPaths
Init NanoCpus CpuShares Memory CgroupParent BlkioWeight BlkioWeightDevice
BlkioDeviceReadBps BlkioDeviceWriteBps BlkioDeviceReadIOps BlkioDeviceWriteIOps
CpuPeriod CpuQuota CpuRealtimePeriod CpuRealtimeRuntime CpusetCpus CpusetMems
Devices DeviceCgroupRules DeviceRequests KernelMemory KernelMemoryTCP
MemoryReservation MemorySwap MemorySwappiness OomKillDisable PidsLimit Ulimits
CpuCount CpuPercent IOMaximumIOps IOMaximumBandwidth Mounts OomScoreAdj Annotations
`)

var mountFields = fieldSet(`Type Source Target ReadOnly Consistency BindOptions VolumeOptions TmpfsOptions`)

func fieldSet(values string) map[string]bool {
	result := map[string]bool{}
	for _, value := range strings.Fields(values) {
		result[value] = true
	}
	return result
}

func selected(mapping map[string]any, keys map[string]bool) map[string]any {
	result := map[string]any{}
	for key, value := range mapping {
		if keys[key] {
			result[key] = deepCopy(value)
		}
	}
	return result
}

func deepCopy(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		copied := make(map[string]any, len(typed))
		for key, item := range typed {
			copied[key] = deepCopy(item)
		}
		return copied
	case []any:
		copied := make([]any, len(typed))
		for index, item := range typed {
			copied[index] = deepCopy(item)
		}
		return copied
	default:
		return value
	}
}

func asMap(value any) map[string]any {
	result, _ := value.(map[string]any)
	return result
}

func asList(value any) []any {
	result, _ := value.([]any)
	return result
}

func asString(value any) string {
	text, _ := value.(string)
	return text
}

func asBool(value any) bool {
	result, _ := value.(bool)
	return result
}

func truthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		return typed != ""
	case json.Number:
		return typed.String() != "0" && typed.String() != "0.0"
	case float64:
		return typed != 0
	case int:
		return typed != 0
	case []any:
		return len(typed) > 0
	case map[string]any:
		return len(typed) > 0
	default:
		return true
	}
}

func firstPartition(entry string) string {
	key, _, _ := strings.Cut(entry, "=")
	return key
}

func partitionValue(entry string) string {
	_, value, _ := strings.Cut(entry, "=")
	return value
}

// NetworkEndpoints copies the endpoint configuration without the container's
// own identifiers, which Docker refuses in a replacement attachment.
func NetworkEndpoints(container map[string]any) (map[string]map[string]any, error) {
	endpoints := map[string]map[string]any{}
	identifier := asString(container["Id"])
	networks := asMap(asMap(container["NetworkSettings"])["Networks"])
	for name, raw := range networks {
		original := asMap(raw)
		if name == "" || original == nil {
			return nil, safeFailure("容器網路設定不受支援，原有服務未變更。")
		}
		endpoint := selected(original, fieldSet("IPAMConfig Links Aliases DriverOpts"))
		if config := asMap(endpoint["IPAMConfig"]); config != nil && truthy(endpoint["IPAMConfig"]) {
			endpoint["IPAMConfig"] = selected(config, fieldSet("IPv4Address IPv6Address LinkLocalIPs"))
		}
		if aliases, ok := endpoint["Aliases"].([]any); ok {
			filtered := []any{}
			short := identifier
			if len(short) > 12 {
				short = short[:12]
			}
			for _, alias := range aliases {
				if alias != identifier && alias != short {
					filtered = append(filtered, alias)
				}
			}
			endpoint["Aliases"] = filtered
		}
		endpoints[name] = endpoint
	}
	return endpoints, nil
}

// PrimaryNetwork resolves which network owns HostConfig.NetworkMode for the
// create payload, mirroring the upgrade.sh resolution exactly: the mode may
// name the network ("default" maps to "bridge" when attached) or carry its
// ID (matched via the NetworkSettings NetworkID). A mode resolving to no
// attached network is only safe for a single-network container; more than one
// candidate means the rebuilt topology would be a guess and is refused.
func PrimaryNetwork(container map[string]any, endpoints map[string]map[string]any) (string, error) {
	mode := asString(asMap(container["HostConfig"])["NetworkMode"])
	if mode == "default" {
		if _, found := endpoints["bridge"]; found {
			mode = "bridge"
		}
	}
	if _, found := endpoints[mode]; found {
		return mode, nil
	}
	networks := asMap(asMap(container["NetworkSettings"])["Networks"])
	for name, raw := range networks {
		if _, present := endpoints[name]; present && asString(asMap(raw)["NetworkID"]) == mode {
			return name, nil
		}
	}
	names := sortedKeys(endpoints)
	switch len(names) {
	case 0:
		return "", nil
	case 1:
		return names[0], nil
	}
	return "", safeFailure("容器網路模式對應不到已連接的網路，多網路拓樸不猜測，原有服務未變更。")
}

// TargetFingerprint hashes the confidential container configuration instead of
// persisting it.
func TargetFingerprint(container map[string]any) (string, error) {
	endpoints, err := NetworkEndpoints(container)
	if err != nil {
		return "", err
	}
	mounts := container["Mounts"]
	if reported, ok := mounts.([]any); ok {
		ordered := slices.Clone(reported)
		// Docker can change inspect's mount order between calls for the same container.
		sort.SliceStable(ordered, func(i, j int) bool {
			return asString(asMap(ordered[i])["Destination"]) < asString(asMap(ordered[j])["Destination"])
		})
		mounts = ordered
	}
	material := map[string]any{
		"Config": container["Config"], "HostConfig": container["HostConfig"],
		"Mounts": mounts, "Networks": endpoints,
	}
	encoded, err := marshalASCII(material)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

// ImageVersion reads the version the image advertises, preferring the
// VIDORA_VERSION environment entry.
func ImageVersion(image map[string]any) any {
	config := asMap(image["Config"])
	value := ""
	for _, entry := range asList(config["Env"]) {
		text, ok := entry.(string)
		if ok && strings.HasPrefix(text, "VIDORA_VERSION=") {
			value = partitionValue(text)
			break
		}
	}
	if value == "" {
		value = asString(asMap(config["Labels"])["org.opencontainers.image.version"])
	}
	if versionPattern.MatchString(value) {
		return value
	}
	return nil
}

// olderRelease guards the official stable update channel when both images
// identify a comparable release. Same-version rebuilds can still be installed.
func olderRelease(candidate, current string) bool {
	latest, latestOK := releaseNumbers(candidate)
	running, runningOK := releaseNumbers(current)
	return latestOK && runningOK && slices.Compare(latest[:], running[:]) < 0
}

func releaseNumbers(version string) ([3]uint64, bool) {
	var numbers [3]uint64
	release, _, _ := strings.Cut(strings.TrimPrefix(version, "v"), "+")
	parts := strings.Split(release, ".")
	if len(parts) != len(numbers) {
		return numbers, false
	}
	for i, part := range parts {
		value, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return numbers, false
		}
		numbers[i] = value
	}
	return numbers, true
}

// ImagePlatform returns the linux/<arch>[/variant] platform a replacement may
// safely use.
func ImagePlatform(image map[string]any) (string, error) {
	operatingSystem := asString(image["Os"])
	architecture := asString(image["Architecture"])
	architecturePattern := regexp.MustCompile(`^[a-z0-9_]+$`)
	variantPattern := regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	if operatingSystem != "linux" || !architecturePattern.MatchString(architecture) {
		return "", safeFailure("無法確認映像檔平台，原有服務未變更。")
	}
	variant := ""
	if raw := image["Variant"]; truthy(raw) {
		text, ok := raw.(string)
		if !ok || !variantPattern.MatchString(text) {
			return "", safeFailure("無法確認映像檔平台，原有服務未變更。")
		}
		variant = text
	}
	result := operatingSystem + "/" + architecture
	if variant != "" {
		result += "/" + variant
	}
	if !platformPattern.MatchString(result) {
		return "", safeFailure("無法確認映像檔平台，原有服務未變更。")
	}
	return result, nil
}

func mountDestination(binding string) string {
	pieces := strings.Split(binding, ":")
	if len(pieces) == 1 {
		return pieces[0]
	}
	if len(pieces) == 2 && !strings.HasPrefix(pieces[1], "/") {
		return pieces[0]
	}
	if len(pieces) == 2 || len(pieces) == 3 {
		return pieces[1]
	}
	return ""
}

func mountOptions(binding string) string {
	pieces := strings.Split(binding, ":")
	if len(pieces) == 3 {
		return pieces[2]
	}
	if len(pieces) == 2 && !strings.HasPrefix(pieces[1], "/") {
		return pieces[1]
	}
	return ""
}

// posixNormpath mirrors posixpath.normpath, which preserves exactly two
// leading slashes instead of collapsing them the way path.Clean does.
func posixNormpath(value string) string {
	if value == "" {
		return "."
	}
	slashes := 0
	if strings.HasPrefix(value, "/") {
		slashes = 1
		if strings.HasPrefix(value, "//") && !strings.HasPrefix(value, "///") {
			slashes = 2
		}
	}
	parts := []string{}
	for _, part := range strings.Split(value, "/") {
		switch part {
		case "", ".":
			continue
		case "..":
			if len(parts) > 0 && parts[len(parts)-1] != ".." {
				parts = parts[:len(parts)-1]
			} else if slashes == 0 {
				parts = append(parts, part)
			}
		default:
			parts = append(parts, part)
		}
	}
	result := strings.Repeat("/", slashes) + strings.Join(parts, "/")
	if result == "" {
		return "."
	}
	return result
}

func dataDirectory(container map[string]any) (string, error) {
	config := asMap(container["Config"])
	dataDir := "/data"
	for _, entry := range asList(config["Env"]) {
		text, ok := entry.(string)
		if ok && strings.HasPrefix(text, "VIDORA_DATA_DIR=") {
			dataDir = partitionValue(text)
			break
		}
	}
	clean := posixNormpath(dataDir)
	if !strings.HasPrefix(dataDir, "/") || clean != dataDir || dataDir == "/" {
		return "", safeFailure("資料目錄必須使用明確的持久化掛載，原有服務未變更。")
	}
	return dataDir, nil
}

// PreserveMounts rewrites the replacement HostConfig so every existing bind,
// volume and tmpfs remains available and the data directory stays writable.
func PreserveMounts(container map[string]any, hostConfig map[string]any) error {
	dataDir, err := dataDirectory(container)
	if err != nil {
		return err
	}
	actual := asList(container["Mounts"])
	covering := []map[string]any{}
	for _, raw := range actual {
		mount := asMap(raw)
		destination := asString(mount["Destination"])
		if destination == "" {
			continue
		}
		if dataDir == destination || strings.HasPrefix(dataDir, strings.TrimRight(destination, "/")+"/") {
			covering = append(covering, mount)
		}
	}
	sort.SliceStable(covering, func(i, j int) bool {
		return len(asString(covering[i]["Destination"])) > len(asString(covering[j]["Destination"]))
	})
	if len(covering) == 0 {
		return safeFailure("找不到可寫入的持久化資料掛載，原有服務未變更。")
	}
	top := covering[0]
	kind := asString(top["Type"])
	if (kind != "bind" && kind != "volume") || !asBool(top["RW"]) {
		return safeFailure("找不到可寫入的持久化資料掛載，原有服務未變更。")
	}

	binds := asList(hostConfig["Binds"])
	mounts := []any{}
	for _, raw := range asList(hostConfig["Mounts"]) {
		mounts = append(mounts, selected(asMap(raw), mountFields))
	}
	targets := map[string]bool{}
	for _, raw := range binds {
		targets[mountDestination(asString(raw))] = true
	}
	for _, raw := range mounts {
		targets[asString(asMap(raw)["Target"])] = true
	}
	for key := range asMap(hostConfig["Tmpfs"]) {
		targets[key] = true
	}
	for _, raw := range actual {
		mount := asMap(raw)
		kind := asString(mount["Type"])
		destination := asString(mount["Destination"])
		if (kind != "bind" && kind != "volume" && kind != "tmpfs") || !strings.HasPrefix(destination, "/") {
			return safeFailure("容器掛載方式不受支援，原有服務未變更。")
		}
		if kind == "volume" {
			name := asString(mount["Name"])
			if !volumeNamePattern.MatchString(name) {
				return safeFailure("無法保留原有資料卷，原有服務未變更。")
			}
			for index, raw := range binds {
				if mountDestination(asString(raw)) == destination {
					options := mountOptions(asString(raw))
					binding := name + ":" + destination
					if options != "" {
						binding += ":" + options
					}
					binds[index] = binding
				}
			}
			for _, raw := range mounts {
				entry := asMap(raw)
				if asString(entry["Target"]) == destination {
					entry["Source"] = name
				}
			}
			if !targets[destination] {
				mounts = append(mounts, map[string]any{
					"Type": "volume", "Source": name, "Target": destination,
					"ReadOnly": !asBoolDefault(mount["RW"], true),
				})
			}
		} else if !targets[destination] {
			if kind == "tmpfs" {
				return safeFailure("無法完整保留暫存掛載設定，原有服務未變更。")
			}
			source := asString(mount["Source"])
			if !strings.HasPrefix(source, "/") {
				return safeFailure("無法保留原有資料掛載，原有服務未變更。")
			}
			propagation := asString(mount["Propagation"])
			if propagation == "" {
				propagation = "rprivate"
			}
			mounts = append(mounts, map[string]any{
				"Type": "bind", "Source": source, "Target": destination,
				"ReadOnly":    !asBoolDefault(mount["RW"], true),
				"BindOptions": map[string]any{"Propagation": propagation},
			})
		}
		targets[destination] = true
	}

	actualDestinations := map[string]bool{}
	for _, raw := range actual {
		actualDestinations[asString(asMap(raw)["Destination"])] = true
	}
	for key := range asMap(asMap(container["Config"])["Volumes"]) {
		if !actualDestinations[key] {
			return safeFailure("容器資料卷設定不完整，原有服務未變更。")
		}
	}
	if len(binds) > 0 {
		hostConfig["Binds"] = binds
	}
	if len(mounts) > 0 {
		hostConfig["Mounts"] = mounts
	}
	return nil
}

func asBoolDefault(value any, fallback bool) bool {
	if result, ok := value.(bool); ok {
		return result
	}
	return fallback
}

// ReplacementSpecification builds the create payload for the new container.
func ReplacementSpecification(container map[string]any, imageID, operationID string, newImage map[string]any) (map[string]any, error) {
	original := asMap(container["HostConfig"])
	if truthy(original["AutoRemove"]) || truthy(original["VolumesFrom"]) ||
		truthy(original["Links"]) || truthy(original["ContainerIDFile"]) {
		return nil, safeFailure("此容器設定不支援安全還原，原有服務未變更。")
	}
	for _, field := range []string{"NetworkMode", "IpcMode", "PidMode", "UTSMode"} {
		if strings.HasPrefix(asString(original[field]), "container:") {
			return nil, safeFailure("共用容器命名空間不支援安全更新，原有服務未變更。")
		}
	}
	config := selected(asMap(container["Config"]), configFields)
	for key := range asMap(config["Labels"]) {
		if strings.HasPrefix(key, "com.docker.swarm.") {
			return nil, safeFailure("此更新服務不支援 Swarm 管理的容器。")
		}
	}
	healthcheck := asMap(config["Healthcheck"])
	test := asList(healthcheck["Test"])
	if len(test) == 0 || asString(test[0]) == "NONE" {
		return nil, safeFailure("容器必須啟用 Docker 健康檢查，原有服務未變更。")
	}
	hostConfig := selected(original, hostConfigFields)
	if err := PreserveMounts(container, hostConfig); err != nil {
		return nil, err
	}
	config["Image"] = imageID
	if newImage != nil {
		metadata := map[string]bool{"VIDORA_VERSION": true, "VIDORA_BUILD_COMMIT": true}
		env := []any{}
		for _, entry := range asList(config["Env"]) {
			if !metadata[firstPartition(asString(entry))] {
				env = append(env, entry)
			}
		}
		for _, entry := range asList(asMap(newImage["Config"])["Env"]) {
			if metadata[firstPartition(asString(entry))] {
				env = append(env, entry)
			}
		}
		config["Env"] = env
	}
	labels := asMap(config["Labels"])
	merged := map[string]any{}
	for key, value := range labels {
		merged[key] = value
	}
	merged[OperationLabel] = operationID
	config["Labels"] = merged
	config["HostConfig"] = hostConfig
	endpoints, err := NetworkEndpoints(container)
	if err != nil {
		return nil, err
	}
	if mode := asString(original["NetworkMode"]); mode != "host" && mode != "none" {
		endpointMap := map[string]any{}
		for name, endpoint := range endpoints {
			endpointMap[name] = endpoint
		}
		config["NetworkingConfig"] = map[string]any{"EndpointsConfig": endpointMap}
	}
	return config, nil
}

// marshalASCII matches json.dumps(..., sort_keys=True,
// separators=(",", ":")) with its default ensure_ascii=True.
func marshalASCII(value any) ([]byte, error) {
	compact, err := marshalPython(value)
	if err != nil {
		return nil, err
	}
	var builder strings.Builder
	for _, char := range string(compact) {
		if char < 0x80 {
			builder.WriteRune(char)
			continue
		}
		if char > 0xFFFF {
			char -= 0x10000
			builder.WriteString(fmt.Sprintf(`\u%04x\u%04x`, 0xD800+(char>>10), 0xDC00+(char&0x3FF)))
			continue
		}
		builder.WriteString(fmt.Sprintf(`\u%04x`, char))
	}
	return []byte(builder.String()), nil
}

// marshalUnicode matches json.dumps(..., ensure_ascii=False,
// separators=(",", ":")), which is what the HTTP API and the journal use.
func marshalUnicode(value any) ([]byte, error) {
	return marshalPython(value)
}

// marshalPython renders compact JSON with HTML escaping disabled; callers that
// need Python's default ASCII output wrap it with marshalASCII.
func marshalPython(value any) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buffer.Bytes(), []byte("\n")), nil
}
