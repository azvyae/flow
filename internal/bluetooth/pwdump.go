package bluetooth

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/azvyae/swara/internal/core"
)

// This file turns pw-dump's JSON into the little Swara needs: the Bluetooth
// devices, their profiles and codecs, and the nodes that play through them.
// It has no build tag so its tests run on every system.
//
// How PipeWire 1.6 lays this out (spa/plugins/bluez5/bluez5-device.c,
// media-sink.c and a2dp-codec-ldac.c):
//
//   - A headset is a Device with device.api = "bluez5". Its EnumProfile param
//     has one profile per codec ("a2dp-sink-sbc", "a2dp-sink-aac", ...); the
//     codec PipeWire likes best gets the bare name "a2dp-sink". Setting the
//     Profile param to one of those indexes switches the codec.
//   - Its sink is a Node (node.name "bluez_output.<address>.<n>") whose props
//     say which device it belongs to (device.id) and which codec is in use
//     right now (api.bluez5.codec).
//   - While LDAC is active the node has an extra Props entry "quality":
//     -1 auto, 0 hq, 1 sq, 2 mq. Writing it changes the encoder on the next
//     packet. The node is rebuilt on every reconnect and codec switch, and
//     then starts again from the device setting bluez5.a2dp.ldac.quality.

const (
	typeNode   = "PipeWire:Interface:Node"
	typeDevice = "PipeWire:Interface:Device"
	apiBluez   = "bluez5"
	classSink  = "Audio/Sink"
)

// dumpObject is one element of pw-dump's output. In monitor mode a removed
// object comes as {"id": N, "info": null} without a type.
type dumpObject struct {
	ID          uint32    `json:"id"`
	Type        string    `json:"type"`
	Permissions []string  `json:"permissions"`
	Info        *dumpInfo `json:"info"`
}

type dumpInfo struct {
	Props  map[string]json.RawMessage `json:"props"`
	Params map[string]json.RawMessage `json:"params"`
}

// profile is one entry of a device's EnumProfile.
type profile struct {
	Index       int64
	Name        string
	Description string
	Priority    int64
	Available   string
	Sink        bool // the profile creates a playback node
	Source      bool // the profile creates a capture node (headset modes)
}

// device is a Bluetooth headset as PipeWire sees it.
type device struct {
	ID          uint32
	Writable    bool
	Name        string // device.name, "bluez_card.<address>"
	Address     string // api.bluez5.address
	Profiles    []profile
	Current     int64            // index of the active profile, -1 = unknown
	CodecLabels map[int64]string // PipeWire's codec number -> its description
	Codec       string           // Props.bluetoothAudioCodec when PipeWire names it
}

// node is a playback or capture node of a Bluetooth device.
type node struct {
	ID            uint32
	Serial        int64 // object.serial: unique for the life of the daemon, unlike the ID
	Writable      bool
	Name          string // node.name
	DeviceID      uint32
	HasDevice     bool
	Class         string // media.class
	Codec         string // api.bluez5.codec
	Profile       string // api.bluez5.profile
	Quality       *int64 // LDAC quality, nil when the codec has no such setting
	QualityLabels map[int64]string
}

// graph is the Bluetooth part of PipeWire's object list.
type graph struct {
	devices map[uint32]*device
	nodes   map[uint32]*node
}

func newGraph() *graph {
	return &graph{devices: map[uint32]*device{}, nodes: map[uint32]*node{}}
}

// readBatch reads one JSON array of objects from pw-dump and applies it. It
// reports whether anything Swara shows has changed. io.EOF means the stream
// ended cleanly between two arrays.
func readBatch(dec *json.Decoder, g *graph) (changed bool, err error) {
	return readBatchWith(dec, g.apply)
}

// readBatchWith is readBatch with the caller deciding how an object is
// applied (the monitor takes its lock around each one).
func readBatchWith(dec *json.Decoder, apply func(*dumpObject) bool) (changed bool, err error) {
	tok, err := dec.Token()
	if err != nil {
		return false, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '[' {
		return false, fmt.Errorf("pw-dump: expected an array, got %v", tok)
	}
	for dec.More() {
		var o dumpObject
		if err := dec.Decode(&o); err != nil {
			return changed, unexpectedEOF(err)
		}
		if apply(&o) {
			changed = true
		}
	}
	if _, err := dec.Token(); err != nil {
		return changed, unexpectedEOF(err)
	}
	return changed, nil
}

// unexpectedEOF keeps io.EOF for "ended between arrays" only.
func unexpectedEOF(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// parseDump reads a complete one-shot pw-dump output.
func parseDump(r io.Reader) (*graph, error) {
	g := newGraph()
	if _, err := readBatch(json.NewDecoder(r), g); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("pw-dump: empty output")
		}
		return nil, err
	}
	return g, nil
}

// apply stores, replaces or removes one object and reports whether the
// Bluetooth state changed. Updates always carry the whole object.
func (g *graph) apply(o *dumpObject) bool {
	var (
		newDev  *device
		newNode *node
	)
	if o.Info != nil && propString(o.Info.Props, "device.api") == apiBluez {
		switch o.Type {
		case typeDevice:
			newDev = parseDevice(o)
		case typeNode:
			newNode = parseNode(o)
		}
	}
	oldDev, oldNode := g.devices[o.ID], g.nodes[o.ID]
	if reflect.DeepEqual(oldDev, newDev) && reflect.DeepEqual(oldNode, newNode) {
		return false
	}
	delete(g.devices, o.ID)
	delete(g.nodes, o.ID)
	if newDev != nil {
		g.devices[o.ID] = newDev
	}
	if newNode != nil {
		g.nodes[o.ID] = newNode
	}
	return true
}

func writable(permissions []string) bool {
	return slices.Contains(permissions, "w")
}

func parseDevice(o *dumpObject) *device {
	d := &device{
		ID:       o.ID,
		Writable: writable(o.Permissions),
		Name:     propString(o.Info.Props, "device.name"),
		Address:  propString(o.Info.Props, "api.bluez5.address"),
		Current:  -1,
	}
	type rawProfile struct {
		Index       *int64              `json:"index"`
		Name        string              `json:"name"`
		Description string              `json:"description"`
		Priority    int64               `json:"priority"`
		Available   string              `json:"available"`
		Classes     [][]json.RawMessage `json:"classes"`
	}
	var enum []rawProfile
	_ = json.Unmarshal(o.Info.Params["EnumProfile"], &enum)
	for _, p := range enum {
		if p.Index == nil {
			continue
		}
		out := profile{Index: *p.Index, Name: p.Name, Description: p.Description, Priority: p.Priority, Available: p.Available}
		for _, class := range p.Classes {
			if len(class) == 0 {
				continue
			}
			var name string
			_ = json.Unmarshal(class[0], &name)
			switch name {
			case classSink:
				out.Sink = true
			case "Audio/Source":
				out.Source = true
			}
		}
		d.Profiles = append(d.Profiles, out)
	}
	var current []rawProfile
	_ = json.Unmarshal(o.Info.Params["Profile"], &current)
	if len(current) > 0 && current[0].Index != nil {
		d.Current = *current[0].Index
	}

	for _, info := range propInfos(o.Info.Params["PropInfo"]) {
		if info.ID == "bluetoothAudioCodec" {
			d.CodecLabels = info.intLabels()
		}
	}
	for _, props := range propObjects(o.Info.Params["Props"]) {
		if raw, ok := props["bluetoothAudioCodec"]; ok {
			// PipeWire prints the codec's name, or a bare number when no codec is set.
			var name string
			if json.Unmarshal(raw, &name) == nil {
				d.Codec = name
			}
		}
	}
	return d
}

func parseNode(o *dumpObject) *node {
	n := &node{
		ID:       o.ID,
		Writable: writable(o.Permissions),
		Name:     propString(o.Info.Props, "node.name"),
		Class:    propString(o.Info.Props, "media.class"),
		Codec:    propString(o.Info.Props, "api.bluez5.codec"),
		Profile:  propString(o.Info.Props, "api.bluez5.profile"),
	}
	n.Serial, _ = propInt(o.Info.Props, "object.serial")
	if id, ok := propInt(o.Info.Props, "device.id"); ok && id >= 0 {
		n.DeviceID, n.HasDevice = uint32(id), true
	}
	// The codec's own settings follow the converter's and the sink's in the
	// Props list. The resampler also has a PropInfo with the id "quality",
	// but its value lives in the "params" list, never as a top-level key.
	for _, props := range propObjects(o.Info.Params["Props"]) {
		raw, ok := props["quality"]
		if !ok {
			continue
		}
		var q int64
		if json.Unmarshal(raw, &q) == nil {
			n.Quality = &q
			break
		}
	}
	if n.Quality != nil {
		for _, info := range propInfos(o.Info.Params["PropInfo"]) {
			if info.ID == "quality" && !info.Params {
				if labels := info.intLabels(); len(labels) > 0 {
					n.QualityLabels = labels
				}
			}
		}
	}
	return n
}

// propInfo is one entry of a PropInfo param.
type propInfo struct {
	ID     string            `json:"id"`
	Params bool              `json:"params"` // true: set through the "params" list, not as a key
	Labels []json.RawMessage `json:"labels"` // value, label, value, label, ...
}

func propInfos(raw json.RawMessage) []propInfo {
	var out []propInfo
	_ = json.Unmarshal(raw, &out)
	return out
}

// intLabels returns the labels of an enumeration with integer values.
func (p propInfo) intLabels() map[int64]string {
	out := map[int64]string{}
	for i := 0; i+1 < len(p.Labels); i += 2 {
		var value int64
		var label string
		if json.Unmarshal(p.Labels[i], &value) != nil || json.Unmarshal(p.Labels[i+1], &label) != nil {
			continue
		}
		out[value] = label
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func propObjects(raw json.RawMessage) []map[string]json.RawMessage {
	var out []map[string]json.RawMessage
	_ = json.Unmarshal(raw, &out)
	return out
}

// propString reads a property that pw-dump may print as a string, a number or
// a boolean, depending on what the value looks like.
func propString(props map[string]json.RawMessage, key string) string {
	raw, ok := props[key]
	if !ok {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	if text := strings.TrimSpace(string(raw)); text != "null" {
		return text
	}
	return ""
}

func propInt(props map[string]json.RawMessage, key string) (int64, bool) {
	n, err := strconv.ParseInt(propString(props, key), 10, 64)
	return n, err == nil
}

// find maps a PipeWire node name to its Bluetooth device and node. The node
// is nil while PipeWire rebuilds it (a codec switch removes the node for a
// moment); the device is then found through the address in the name. Both
// are nil when the name does not belong to a Bluetooth device.
func (g *graph) find(nodeName string) (*device, *node) {
	if nodeName == "" {
		return nil, nil
	}
	for _, n := range g.sortedNodes() {
		if n.Name != nodeName {
			continue
		}
		if !n.HasDevice {
			return nil, nil // for example the BLE MIDI bridge: Bluetooth, but not a headset
		}
		if dev := g.devices[n.DeviceID]; dev != nil {
			return dev, n
		}
		return nil, nil
	}
	address := addressFromNodeName(nodeName)
	if address == "" {
		return nil, nil
	}
	for _, id := range sortedKeys(g.devices) {
		if dev := g.devices[id]; normalizeAddress(dev.Address) == address {
			return dev, g.sinkOf(dev)
		}
	}
	return nil, nil
}

// sinkOf returns the playback node of a device, nil if it has none right now.
func (g *graph) sinkOf(dev *device) *node {
	for _, n := range g.sortedNodes() {
		if n.HasDevice && n.DeviceID == dev.ID && n.Class == classSink {
			return n
		}
	}
	return nil
}

func (g *graph) sortedNodes() []*node {
	out := make([]*node, 0, len(g.nodes))
	for _, id := range sortedKeys(g.nodes) {
		out = append(out, g.nodes[id])
	}
	return out
}

func sortedKeys[V any](m map[uint32]V) []uint32 {
	keys := make([]uint32, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// addressFromNodeName extracts the device address from
// "bluez_output.AA_BB_CC_DD_EE_FF.1" (WirePlumber's naming). It returns ""
// for names that do not come from the Bluetooth monitor.
func addressFromNodeName(name string) string {
	rest, ok := strings.CutPrefix(name, "bluez_output.")
	if !ok {
		if rest, ok = strings.CutPrefix(name, "bluez_input."); !ok {
			return ""
		}
	}
	if i := strings.LastIndexByte(rest, '.'); i >= 0 {
		if _, err := strconv.Atoi(rest[i+1:]); err == nil {
			rest = rest[:i]
		}
	}
	return normalizeAddress(rest)
}

func normalizeAddress(address string) string {
	return strings.ToUpper(strings.ReplaceAll(address, ":", "_"))
}

// Profile families that carry music to a headset. Headset (HSP/HFP) and
// hearing aid profiles are left out: Swara reports them when they are active
// but does not offer to switch to them.
var musicFamilies = []string{"a2dp-sink", "a2dp-duplex", "bap-sink", "bap-duplex"}

// splitProfileName separates "a2dp-sink-sbc_xq" into its family and codec.
// The codec is "" for the bare family name, which PipeWire gives to the
// codec it prefers. ok is false for profiles that are not music profiles.
func splitProfileName(name string) (family, codec string, ok bool) {
	for _, f := range musicFamilies {
		if name == f {
			return f, "", true
		}
		if rest, found := strings.CutPrefix(name, f+"-"); found && rest != "" {
			return f, rest, true
		}
	}
	return "", "", false
}

// choice is one codec the user can pick, and the profile that selects it.
type choice struct {
	codec   core.BluetoothCodec
	profile profile
}

// choices lists the codecs a device offers for music, best first (PipeWire's
// own order of preference).
func (g *graph) choices(dev *device, n *node) []choice {
	byCodec := map[string]choice{}
	for _, p := range dev.Profiles {
		if !p.Sink || p.Available == "no" {
			continue
		}
		_, codec, ok := splitProfileName(p.Name)
		if !ok {
			continue
		}
		pwLabel := ""
		if codec == "" {
			codec, pwLabel = baseProfileCodec(dev, n, p)
			if codec == "" {
				continue // PipeWire did not say which codec this is; do not guess
			}
		}
		if pwLabel == "" {
			pwLabel = codecFromDescription(p.Description, labelValues(dev.CodecLabels))
		}
		c := choice{codec: describeCodec(codec, pwLabel), profile: p}
		if old, seen := byCodec[codec]; !seen || betterProfile(dev, p, old.profile) {
			byCodec[codec] = c
		}
	}
	out := make([]choice, 0, len(byCodec))
	for _, c := range byCodec {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].profile.Priority != out[j].profile.Priority {
			return out[i].profile.Priority > out[j].profile.Priority
		}
		return out[i].profile.Index < out[j].profile.Index
	})
	return out
}

// betterProfile picks between two profiles of the same codec (LE Audio has a
// playback-only and a duplex one): the active one, then playback only, then
// PipeWire's priority.
func betterProfile(dev *device, a, b profile) bool {
	if (a.Index == dev.Current) != (b.Index == dev.Current) {
		return a.Index == dev.Current
	}
	if a.Source != b.Source {
		return !a.Source
	}
	return a.Priority > b.Priority
}

// baseProfileCodec works out which codec the bare "a2dp-sink" profile stands
// for, using only what PipeWire reports:
//
//  1. the description of the profile ends with the codec's description, and
//     the device's codec list (PropInfo) says which descriptions exist;
//  2. if that profile is the active one, the node (or the device) names the
//     codec outright;
//  3. the description is matched against the descriptions of known codecs.
//
// It returns "" when none of these gives an answer.
func baseProfileCodec(dev *device, n *node, p profile) (codec, pwLabel string) {
	if label := codecFromDescription(p.Description, labelValues(dev.CodecLabels)); label != "" {
		if id := codecIDForDescription(label); id != "" {
			return id, label
		}
		pwLabel = label
	}
	if p.Index == dev.Current {
		if n != nil && n.Codec != "" {
			return n.Codec, pwLabel
		}
		if dev.Codec != "" {
			return dev.Codec, pwLabel
		}
	}
	if label := codecFromDescription(p.Description, tableDescriptions()); label != "" {
		return codecIDForDescription(label), label
	}
	return "", ""
}

func labelValues(m map[int64]string) []string {
	out := make([]string, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

// ldacQualityNames is the fallback for a node that reports a quality number
// without labels: libldac's LDACBT_EQMID_HQ/SQ/MQ and PipeWire's "auto".
var ldacQualityNames = map[int64]string{-1: LdacAuto, 0: LdacHQ, 1: LdacSQ, 2: LdacMQ}

// ldacQuality returns the node's LDAC quality name, "" when LDAC is not in
// use or the node does not expose the setting.
func ldacQuality(n *node) string {
	if n == nil || n.Codec != "ldac" || n.Quality == nil {
		return ""
	}
	name := n.QualityLabels[*n.Quality]
	if name == "" {
		name = ldacQualityNames[*n.Quality]
	}
	if !validQuality(name) {
		return ""
	}
	return name
}

// ldacQualityValue is the number PipeWire expects for a quality name.
func ldacQualityValue(n *node, quality string) (int64, bool) {
	for value, name := range n.QualityLabels {
		if name == quality {
			return value, true
		}
	}
	for value, name := range ldacQualityNames {
		if name == quality {
			return value, true
		}
	}
	return 0, false
}

// info builds what the frontend shows. canWrite says whether Swara is able to
// send changes at all (pw-cli is installed).
func (g *graph) info(dev *device, n *node, canWrite bool) *core.BluetoothInfo {
	out := &core.BluetoothInfo{Available: []core.BluetoothCodec{}}
	// Only a node plays audio, so only a node proves which codec is in use.
	// Without one (profile "off", or the moment of a switch) it is unknown.
	if n != nil {
		out.Codec = n.Codec
	}
	for _, c := range g.choices(dev, n) {
		out.Available = append(out.Available, c.codec)
		if c.codec.ID == out.Codec {
			out.CodecLabel = c.codec.Label
		} else if canWrite && dev.Writable {
			out.CanSwitch = true
		}
	}
	if out.Codec != "" && out.CodecLabel == "" {
		out.CodecLabel = codecLabel(out.Codec)
	}
	out.LdacQuality = ldacQuality(n)
	out.CanSetLdacQuality = out.LdacQuality != "" && canWrite && n.Writable
	return out
}
