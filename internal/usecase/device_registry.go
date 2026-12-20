package usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The registry of known devices: $TAMK_HOME/devices.json, mode
// 0600, written atomically (temp file + rename) so a crash mid-write
// never leaves a torn file. Each known device carries a short
// stable numeric id ("1", "2", ...) assigned once and never reused
// for a different device, so --list, --remove <id> and
// --device <id> stay short and unambiguous. A Wi-Fi device whose
// port changed (wireless debugging hands out a new port every time
// it restarts) keeps its id: entries match by host when the serial
// is an endpoint.
//
// The registry also holds the selected default device and the last
// pairing endpoint with its time (host:port only, never the pairing
// code), which is what lets a connect to the pairing port be
// caught and explained. The older device.json selection file is
// migrated into the registry on first save and then removed, so
// there is exactly one source of truth.

// selectedDeviceFile is the legacy device.json shape, read only
// to migrate it into the registry.
type selectedDeviceFile struct {
	Serial    string `json:"serial"`
	Kind      string `json:"kind"`
	UpdatedAt string `json:"updated_at"`
}

type registryDevice struct {
	ID       string `json:"id"`
	Serial   string `json:"serial"`
	Kind     string `json:"kind"`
	Model    string `json:"model,omitempty"`
	LastSeen string `json:"last_seen,omitempty"`
}

type registryPairing struct {
	Endpoint string `json:"endpoint"`
	PairedAt string `json:"paired_at"`
}

type deviceRegistry struct {
	Version     int              `json:"version"`
	NextID      int              `json:"next_id"`
	Selected    string           `json:"selected,omitempty"`
	LastPairing *registryPairing `json:"last_pairing,omitempty"`
	Devices     []registryDevice `json:"devices"`
}

func (uc *DeviceUseCase) registryPath() string {
	if uc.cfg == nil || uc.cfg.TAMKHome == "" {
		return ""
	}
	return filepath.Join(uc.cfg.TAMKHome, "devices.json")
}

func (uc *DeviceUseCase) legacySelectionPath() string {
	if uc.cfg == nil || uc.cfg.TAMKHome == "" {
		return ""
	}
	return filepath.Join(uc.cfg.TAMKHome, "device.json")
}

// loadRegistry reads the registry, migrating the legacy selection
// in memory when devices.json does not exist yet. A missing or
// corrupt file is an empty registry, never an error the user has
// to fix by hand; the next save rewrites it cleanly.
func (uc *DeviceUseCase) loadRegistry() *deviceRegistry {
	reg := &deviceRegistry{Version: 1, NextID: 1}
	path := uc.registryPath()
	if path == "" {
		return reg
	}
	if data, err := os.ReadFile(path); err == nil { // #nosec G304 -- fixed state file under TAMK_HOME
		var loaded deviceRegistry
		if json.Unmarshal(data, &loaded) == nil {
			loaded.sanitize()
			return &loaded
		}
		return reg
	}
	// Legacy device.json: one remembered serial. It becomes the
	// first known device and the selection.
	if legacy := uc.legacySelectionPath(); legacy != "" {
		if data, err := os.ReadFile(legacy); err == nil { // #nosec G304 -- fixed state file under TAMK_HOME
			var file selectedDeviceFile
			if json.Unmarshal(data, &file) == nil && validSerial(file.Serial) {
				reg.upsert(file.Serial, "")
				reg.Selected = file.Serial
			}
		}
	}
	return reg
}

// sanitize drops entries that cannot be trusted (bad serial, bad
// or duplicated id) and repairs the id counter, so a hand-edited
// or torn registry degrades to fewer known devices, not a crash
// or an id collision.
func (r *deviceRegistry) sanitize() {
	if r.Version == 0 {
		r.Version = 1
	}
	seenIDs := map[string]bool{}
	seenSerials := map[string]bool{}
	kept := r.Devices[:0]
	maxID := 0
	for _, d := range r.Devices {
		n, err := strconv.Atoi(d.ID)
		if err != nil || n < 1 || seenIDs[d.ID] || !validSerial(d.Serial) || seenSerials[d.Serial] {
			continue
		}
		seenIDs[d.ID] = true
		seenSerials[d.Serial] = true
		if n > maxID {
			maxID = n
		}
		if d.Kind == "" {
			d.Kind = string(classifySerial(d.Serial))
		}
		kept = append(kept, d)
	}
	r.Devices = kept
	if r.NextID <= maxID {
		r.NextID = maxID + 1
	}
	if r.NextID < 1 {
		r.NextID = 1
	}
	if r.Selected != "" && !validSerial(r.Selected) {
		r.Selected = ""
	}
	if r.LastPairing != nil {
		if _, err := ParseDeviceEndpoint(r.LastPairing.Endpoint); err != nil {
			r.LastPairing = nil
		}
	}
	sort.Slice(r.Devices, func(i, j int) bool {
		a, _ := strconv.Atoi(r.Devices[i].ID)
		b, _ := strconv.Atoi(r.Devices[j].ID)
		return a < b
	})
}

// saveRegistry persists the registry atomically at 0600 and
// removes the legacy selection file it supersedes. Without a
// state root (tests) it is a no-op: ids still work in memory for
// the invocation.
func (uc *DeviceUseCase) saveRegistry(reg *deviceRegistry) error {
	path := uc.registryPath()
	if path == "" {
		return nil
	}
	reg.sanitize()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("could not save the known devices: %w", err)
	}
	data, err := json.MarshalIndent(reg, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("could not save the known devices: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("could not save the known devices: %w", err)
	}
	if legacy := uc.legacySelectionPath(); legacy != "" {
		_ = os.Remove(legacy)
	}
	return nil
}

// upsert records a serial as known, returning its entry. Matching
// is by serial first; a Wi-Fi endpoint also matches an existing
// entry for the same host with an older port, which keeps the id
// stable across wireless-debugging restarts. The selection follows
// the serial when it moves to a new port.
func (r *deviceRegistry) upsert(serial, model string) *registryDevice {
	for i := range r.Devices {
		if r.Devices[i].Serial == serial {
			r.Devices[i].LastSeen = time.Now().UTC().Format(time.RFC3339)
			if model != "" {
				r.Devices[i].Model = model
			}
			return &r.Devices[i]
		}
	}
	if host, ok := endpointHost(serial); ok {
		for i := range r.Devices {
			if other, ok := endpointHost(r.Devices[i].Serial); ok && other == host {
				if r.Selected == r.Devices[i].Serial {
					r.Selected = serial
				}
				r.Devices[i].Serial = serial
				r.Devices[i].Kind = string(MethodWiFi)
				r.Devices[i].LastSeen = time.Now().UTC().Format(time.RFC3339)
				if model != "" {
					r.Devices[i].Model = model
				}
				return &r.Devices[i]
			}
		}
	}
	entry := registryDevice{
		ID:       strconv.Itoa(r.NextID),
		Serial:   serial,
		Kind:     string(classifySerial(serial)),
		Model:    model,
		LastSeen: time.Now().UTC().Format(time.RFC3339),
	}
	r.NextID++
	r.Devices = append(r.Devices, entry)
	return &r.Devices[len(r.Devices)-1]
}

func endpointHost(serial string) (string, bool) {
	endpoint, err := ParseDeviceEndpoint(serial)
	if err != nil {
		return "", false
	}
	host, _, found := strings.Cut(endpoint, ":")
	if strings.HasPrefix(endpoint, "[") {
		if end := strings.Index(endpoint, "]"); end > 0 {
			return endpoint[1:end], true
		}
		return "", false
	}
	return host, found
}

func (r *deviceRegistry) byID(id string) *registryDevice {
	for i := range r.Devices {
		if r.Devices[i].ID == id {
			return &r.Devices[i]
		}
	}
	return nil
}

func (r *deviceRegistry) bySerial(serial string) *registryDevice {
	for i := range r.Devices {
		if r.Devices[i].Serial == serial {
			return &r.Devices[i]
		}
	}
	return nil
}

// knownListText names the known devices for errors that must show
// the valid ids instead of failing bare.
func (r *deviceRegistry) knownListText() string {
	if len(r.Devices) == 0 {
		return "no known devices yet: connect one first with 'tamk device --connect' (guided) or 'tamk device --connect <host:port>', then 'tamk device --list' shows its id"
	}
	parts := make([]string, len(r.Devices))
	for i, d := range r.Devices {
		parts[i] = fmt.Sprintf("%s = %s (%s)", d.ID, d.Serial, d.Kind)
	}
	return "known devices: " + strings.Join(parts, ", ") + " ('tamk device --list' shows their real states)"
}

// isDeviceID reports whether a target is meant as a registry id:
// a short all-digit token. Longer digit strings are left alone as
// possible serials.
func isDeviceID(target string) bool {
	target = strings.TrimSpace(target)
	if target == "" || len(target) > 4 {
		return false
	}
	for _, r := range target {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// resolveTarget turns a user target (registry id, serial or
// host:port) into the serial adb should reach. A registered
// serial wins over an id with the same text; an unknown id fails
// listing the known devices instead of being mistaken for a
// serial that does not exist.
func (uc *DeviceUseCase) resolveTarget(target string) (serial string, fromID bool, err error) {
	target = strings.TrimSpace(target)
	reg := uc.loadRegistry()
	if entry := reg.bySerial(target); entry != nil {
		return entry.Serial, false, nil
	}
	if isDeviceID(target) {
		if entry := reg.byID(target); entry != nil {
			return entry.Serial, true, nil
		}
		return "", false, fmt.Errorf("no known device with id %s: %s", target, reg.knownListText())
	}
	return target, false, nil
}

// --- remembered selection (registry-backed) --------------------------

// Selected returns the remembered default device serial, if any.
func (uc *DeviceUseCase) Selected() (string, bool) {
	selected := uc.loadRegistry().Selected
	if selected == "" {
		return "", false
	}
	return selected, true
}

// Select remembers a device as the default for logs and installs
// and records it as known, so it has an id. Only the serial is
// stored; a pairing code never is.
func (uc *DeviceUseCase) Select(serial string) error {
	if !validSerial(serial) {
		return fmt.Errorf("invalid device %q", serial)
	}
	reg := uc.loadRegistry()
	reg.upsert(serial, "")
	reg.Selected = serial
	return uc.saveRegistry(reg)
}

// ClearSelection forgets the remembered default. The device stays
// known (with its id) until --remove; only the default is cleared.
func (uc *DeviceUseCase) ClearSelection() error {
	reg := uc.loadRegistry()
	if reg.Selected == "" && uc.registryPath() != "" {
		if _, err := os.Stat(uc.registryPath()); os.IsNotExist(err) {
			if _, err := os.Stat(uc.legacySelectionPath()); os.IsNotExist(err) {
				return nil
			}
		}
	}
	reg.Selected = ""
	return uc.saveRegistry(reg)
}

// --- last pairing endpoint -------------------------------------------

// pairingPortMemory is how long a pairing endpoint is remembered
// for the connect-to-pairing-port guard. Pairing ports are
// ephemeral; after this window the same port could legitimately be
// a connect port, so the guard expires instead of blocking forever.
const pairingPortMemory = 2 * time.Hour

// recordPairing remembers the endpoint that just paired (never the
// code), so a connect to that same address is explained on the
// spot instead of refused by the phone.
func (uc *DeviceUseCase) recordPairing(endpoint string) {
	reg := uc.loadRegistry()
	reg.LastPairing = &registryPairing{
		Endpoint: endpoint,
		PairedAt: time.Now().UTC().Format(time.RFC3339),
	}
	_ = uc.saveRegistry(reg)
}

// LastPairingEndpoint is the recently paired endpoint, if any,
// for the guided flow's same-port warning.
func (uc *DeviceUseCase) LastPairingEndpoint() (string, bool) {
	reg := uc.loadRegistry()
	if reg.LastPairing == nil {
		return "", false
	}
	pairedAt, err := time.Parse(time.RFC3339, reg.LastPairing.PairedAt)
	if err != nil || time.Since(pairedAt) > pairingPortMemory {
		return "", false
	}
	return reg.LastPairing.Endpoint, true
}

// isRecentPairingEndpoint reports whether endpoint is the address
// that paired recently: connecting there can only be the
// pairing-port mistake.
func (uc *DeviceUseCase) isRecentPairingEndpoint(endpoint string) bool {
	last, ok := uc.LastPairingEndpoint()
	return ok && last == endpoint
}

// --- listing known + live --------------------------------------------

// mergeKnown combines the registry with the live adb listing:
// live devices are recorded as known (assigning ids), known
// devices adb does not see are reported disconnected, and every
// row carries its id and real state. The merged registry is saved
// when live devices taught it something new.
func (uc *DeviceUseCase) mergeKnown(live []DeviceInfo) []DeviceInfo {
	reg := uc.loadRegistry()
	changed := false
	liveBySerial := map[string]DeviceInfo{}
	for _, d := range live {
		entry := reg.upsert(d.Serial, d.Model)
		liveBySerial[entry.Serial] = d
		changed = true
	}
	if changed {
		_ = uc.saveRegistry(reg)
	}
	devices := make([]DeviceInfo, 0, len(reg.Devices))
	for _, entry := range reg.Devices {
		dev := DeviceInfo{
			ID:       entry.ID,
			Serial:   entry.Serial,
			Kind:     DeviceMethod(entry.Kind),
			Model:    entry.Model,
			State:    "disconnected",
			Known:    true,
			Selected: reg.Selected == entry.Serial,
		}
		if liveDev, ok := liveBySerial[entry.Serial]; ok {
			dev.State = liveDev.State
			dev.Kind = liveDev.Kind
			if liveDev.Model != "" {
				dev.Model = liveDev.Model
			}
			dev.Product = liveDev.Product
		}
		devices = append(devices, dev)
	}
	return devices
}

// KnownDevices is the --list view: every known device with its id
// and the state adb reports right now (ready, unauthorized,
// offline, or known but disconnected). Without adb the known
// devices are still listed as disconnected when the registry has
// any; with neither, the adb guidance is the error.
func (uc *DeviceUseCase) KnownDevices(ctx context.Context) ([]DeviceInfo, error) {
	adb := uc.findADB()
	if adb == "" {
		if devices := uc.mergeKnown(nil); len(devices) > 0 {
			return devices, nil
		}
		return nil, uc.adbMissingError()
	}
	live, err := uc.list(ctx, adb)
	if err != nil {
		return nil, err
	}
	return uc.mergeKnown(live), nil
}

// --- removing ----------------------------------------------------------

// RemoveResult is one `tamk device --remove <id>` outcome.
type RemoveResult struct {
	Device       DeviceInfo
	Disconnected bool
}

// Remove deletes a known device from the registry by id (a serial
// or host:port also works) and disconnects it first when it is a
// Wi-Fi device adb currently sees. An unknown id fails listing the
// known devices. Removing the default also clears the selection.
func (uc *DeviceUseCase) Remove(ctx context.Context, target string) (RemoveResult, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return RemoveResult{}, fmt.Errorf("which device? Use 'tamk device --remove <id>' with an id from 'tamk device --list'")
	}
	reg := uc.loadRegistry()
	entry := reg.bySerial(target)
	if entry == nil && isDeviceID(target) {
		entry = reg.byID(target)
	}
	if entry == nil {
		// An endpoint for a known host with a new port is still
		// that known device.
		if host, ok := endpointHost(target); ok {
			for i := range reg.Devices {
				if other, ok := endpointHost(reg.Devices[i].Serial); ok && other == host {
					entry = &reg.Devices[i]
					break
				}
			}
		}
	}
	if entry == nil {
		return RemoveResult{}, fmt.Errorf("no known device %q to remove: %s", target, reg.knownListText())
	}
	removed := DeviceInfo{
		ID: entry.ID, Serial: entry.Serial,
		Kind: DeviceMethod(entry.Kind), Model: entry.Model,
		State: "disconnected", Known: true,
		Selected: reg.Selected == entry.Serial,
	}

	disconnected := false
	if removed.Kind == MethodWiFi {
		if adb := uc.findADB(); adb != "" {
			if live, err := uc.list(ctx, adb); err == nil {
				for _, d := range live {
					if d.Serial == removed.Serial {
						removed.State = d.State
						out, runErr := uc.adbOutput(ctx, adb, "", "disconnect", removed.Serial)
						if runErr == nil || strings.Contains(out, "disconnected") {
							disconnected = true
						}
					}
				}
			}
		}
	}

	kept := reg.Devices[:0]
	for _, d := range reg.Devices {
		if d.ID != removed.ID {
			kept = append(kept, d)
		}
	}
	reg.Devices = kept
	if reg.Selected == removed.Serial {
		reg.Selected = ""
	}
	if err := uc.saveRegistry(reg); err != nil {
		return RemoveResult{}, err
	}
	return RemoveResult{Device: removed, Disconnected: disconnected}, nil
}
