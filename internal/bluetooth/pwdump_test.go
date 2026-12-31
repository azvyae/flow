package bluetooth

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/azvyae/swara/internal/core"
)

const (
	headsetNode = "bluez_output.AA_BB_CC_11_22_33.1"
	speakerNode = "alsa_output.pci-0000_00_1f.3-platform-skl_hda_dsp_generic.HiFi__Speaker__sink"
)

func loadGraph(t *testing.T, name string) *graph {
	t.Helper()
	f, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	g, err := parseDump(f)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return g
}

func infoFor(t *testing.T, g *graph, nodeName string, canWrite bool) *core.BluetoothInfo {
	t.Helper()
	dev, n := g.find(nodeName)
	if dev == nil {
		return nil
	}
	return g.info(dev, n, canWrite)
}

func TestDesktopHasNoHeadset(t *testing.T) {
	g := loadGraph(t, "desktop.json")
	if len(g.devices) != 0 {
		t.Errorf("devices = %d, want 0", len(g.devices))
	}
	// The BLE MIDI bridge says device.api = bluez5 but belongs to no device.
	for _, name := range []string{speakerNode, "bluez_midi.server", "", "no-such-node", "bluez_output.AA_BB_CC_11_22_33.1"} {
		if info := infoFor(t, g, name, true); info != nil {
			t.Errorf("info(%q) = %+v, want nil", name, info)
		}
	}
}

func TestHeadsetOnAAC(t *testing.T) {
	g := loadGraph(t, "headset-aac.json")
	got := infoFor(t, g, headsetNode, true)
	want := &core.BluetoothInfo{
		Codec:      "aac",
		CodecLabel: "AAC",
		// "a2dp-sink" (no codec in the name, Portuguese description) is AAC.
		Available: []core.BluetoothCodec{
			{ID: "aac", Label: "AAC", BitrateKbps: 320},
			{ID: "sbc", Label: "SBC", BitrateKbps: 328},
			{ID: "sbc_xq", Label: "SBC-XQ", BitrateKbps: 512},
		},
		CanSwitch: true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("info =\n %+v\nwant\n %+v", got, want)
	}
	if ro := infoFor(t, g, headsetNode, false); ro.CanSwitch || ro.CanSetLdacQuality {
		t.Errorf("without pw-cli nothing can be changed, got %+v", ro)
	}
}

func TestHeadsetOnLDAC(t *testing.T) {
	g := loadGraph(t, "headset-ldac.json")
	got := infoFor(t, g, headsetNode, true)
	want := &core.BluetoothInfo{
		Codec:      "ldac",
		CodecLabel: "LDAC",
		Available: []core.BluetoothCodec{
			{ID: "ldac", Label: "LDAC", BitrateKbps: 990},
			{ID: "aptx_hd", Label: "aptX HD", BitrateKbps: 576},
			{ID: "aptx", Label: "aptX", BitrateKbps: 352},
			{ID: "aac", Label: "AAC", BitrateKbps: 320},
			{ID: "sbc", Label: "SBC", BitrateKbps: 328},
			{ID: "sbc_xq", Label: "SBC-XQ", BitrateKbps: 512},
		},
		CanSwitch:         true,
		LdacQuality:       "auto",
		CanSetLdacQuality: true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("info =\n %+v\nwant\n %+v", got, want)
	}
}

func TestInfoJSONHasNoNullList(t *testing.T) {
	g := loadGraph(t, "headset-aac.json")
	dev, _ := g.find(headsetNode)
	dev.Profiles = nil
	out, err := json.Marshal(g.info(dev, nil, true))
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"codec":"","codecLabel":"","available":[],"canSwitch":false,"ldacQuality":"","canSetLdacQuality":false}`
	if string(out) != want {
		t.Errorf("json = %s\nwant   %s", out, want)
	}
}

// While PipeWire rebuilds the node (codec switch) the device is still found
// through the address in the node name, and the codec is honestly unknown.
func TestNodeAwayDuringSwitch(t *testing.T) {
	g := loadGraph(t, "headset-ldac.json")
	_, n := g.find(headsetNode)
	if !g.apply(&dumpObject{ID: n.ID}) {
		t.Fatal("removing the node should count as a change")
	}
	dev, n := g.find(headsetNode)
	if dev == nil || n != nil {
		t.Fatalf("find = %v, %v; want the device without a node", dev, n)
	}
	info := g.info(dev, n, true)
	if info.Codec != "" || info.LdacQuality != "" || info.CanSetLdacQuality {
		t.Errorf("no node means no known codec, got %+v", info)
	}
	if len(info.Available) != 6 || !info.CanSwitch {
		t.Errorf("the choices stay visible, got %+v", info)
	}
}

// A headset in call mode really uses a call codec. Swara says so and offers
// the music codecs, but never the call codecs.
func TestHeadsetInCallMode(t *testing.T) {
	g := loadGraph(t, "headset-aac.json")
	dev, n := g.find(headsetNode)
	n.Codec, n.Profile = "msbc", "headset-head-unit"
	dev.Current = 196865
	info := g.info(dev, n, true)
	if info.Codec != "msbc" || info.CodecLabel != "mSBC" {
		t.Errorf("codec = %q (%q), want msbc (mSBC)", info.Codec, info.CodecLabel)
	}
	var ids []string
	for _, c := range info.Available {
		ids = append(ids, c.ID)
	}
	if got := strings.Join(ids, " "); got != "aac sbc sbc_xq" {
		t.Errorf("available = %q", got)
	}
	if !info.CanSwitch {
		t.Error("switching back to a music codec must be offered")
	}
}

func TestApplyReportsOnlyWhatSwaraShows(t *testing.T) {
	raw, err := os.ReadFile("testdata/headset-ldac.json")
	if err != nil {
		t.Fatal(err)
	}
	var objects []map[string]any
	if err := json.Unmarshal(raw, &objects); err != nil {
		t.Fatal(err)
	}
	g := loadGraph(t, "headset-ldac.json")
	apply := func(obj map[string]any) bool {
		t.Helper()
		b, err := json.Marshal(obj)
		if err != nil {
			t.Fatal(err)
		}
		var o dumpObject
		if err := json.Unmarshal(b, &o); err != nil {
			t.Fatal(err)
		}
		return g.apply(&o)
	}
	node := objects[3]
	props := node["info"].(map[string]any)["params"].(map[string]any)["Props"].([]any)

	if apply(node) {
		t.Error("the same object again is not a change")
	}
	props[0].(map[string]any)["channelVolumes"] = []any{0.5, 0.5}
	if apply(node) {
		t.Error("a volume change is not a Bluetooth change")
	}
	props[2].(map[string]any)["quality"] = 0
	if !apply(node) {
		t.Error("an LDAC quality change is a change")
	}
	if q := infoFor(t, g, headsetNode, true).LdacQuality; q != "hq" {
		t.Errorf("quality = %q, want hq", q)
	}
	if apply(objects[0]) {
		t.Error("the core object is not a Bluetooth change")
	}
	if !apply(map[string]any{"id": node["id"], "info": nil}) {
		t.Error("the node going away is a change")
	}
	if apply(map[string]any{"id": 4242, "info": nil}) {
		t.Error("an unknown object going away is not a change")
	}
}

func TestLdacQualityWithoutLabels(t *testing.T) {
	g := loadGraph(t, "headset-ldac.json")
	_, n := g.find(headsetNode)
	n.QualityLabels = nil
	for value, want := range map[int64]string{-1: "auto", 0: "hq", 1: "sq", 2: "mq", 7: ""} {
		v := value
		n.Quality = &v
		if got := ldacQuality(n); got != want {
			t.Errorf("quality %d = %q, want %q", value, got, want)
		}
	}
	if v, ok := ldacQualityValue(n, "mq"); !ok || v != 2 {
		t.Errorf("value of mq = %d, %v", v, ok)
	}
	n.Codec = "aac" // a "quality" of another codec is not an LDAC quality
	if got := ldacQuality(n); got != "" {
		t.Errorf("quality on AAC = %q, want none", got)
	}
}

func TestMonitorStream(t *testing.T) {
	f, err := os.Open("testdata/monitor-stream.json")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	g := newGraph()
	var sizes []int
	for {
		n := 0
		_, err := readBatchWith(dec, func(o *dumpObject) bool {
			n++
			if g.apply(o) {
				t.Errorf("object %d: a system without Bluetooth never changes Bluetooth state", o.ID)
			}
			return false
		})
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		sizes = append(sizes, n)
	}
	// The whole graph first, then one changed or removed object at a time.
	if want := []int{13, 1, 1, 1, 1, 1, 1, 1}; !reflect.DeepEqual(sizes, want) {
		t.Errorf("batch sizes = %v, want %v", sizes, want)
	}
}

func TestBrokenDump(t *testing.T) {
	for name, input := range map[string]string{
		"empty":     "",
		"not array": `{"id": 1}`,
		"cut off":   `[ {"id": 1, "type": "PipeWire:Interface:Node", "info": {"props": {`,
		"no end":    `[ {"id": 1} `,
	} {
		if _, err := parseDump(strings.NewReader(input)); err == nil {
			t.Errorf("%s: no error", name)
		} else if errors.Is(err, io.EOF) && name != "empty" {
			t.Errorf("%s: a cut-off dump must not look like a clean end: %v", name, err)
		}
	}
}

func TestAddressFromNodeName(t *testing.T) {
	for name, want := range map[string]string{
		"bluez_output.AA_BB_CC_11_22_33.1":       "AA_BB_CC_11_22_33",
		"bluez_output.aa:bb:cc:11:22:33.1":       "AA_BB_CC_11_22_33",
		"bluez_input.AA:BB:CC:11:22:33":          "AA_BB_CC_11_22_33",
		"bluez_output.AA_BB_CC_11_22_33.a2dp":    "AA_BB_CC_11_22_33.A2DP",
		"alsa_output.pci-0000_00_1f.3.HiFi.sink": "",
		"bluez_midi.server":                      "",
	} {
		if got := addressFromNodeName(name); got != want {
			t.Errorf("%q -> %q, want %q", name, got, want)
		}
	}
}

func TestCodecFromDescription(t *testing.T) {
	all := tableDescriptions()
	for _, tc := range []struct {
		description string
		candidates  []string
		want        string
	}{
		{"High Fidelity Playback (A2DP Sink, codec LDAC)", all, "LDAC"},
		{"High Fidelity Playback (A2DP Sink, codec aptX HD)", all, "aptX HD"},
		{"High Fidelity Playback (A2DP Sink, codec aptX)", all, "aptX"},
		{"High Fidelity Playback (A2DP Sink, codec SBC-XQ)", all, "SBC-XQ"},
		{"Reprodução de alta-fidelidade (destino  A2DP, codec AAC)", []string{"AAC", "SBC", "SBC-XQ"}, "AAC"},
		{"高保真回放（A2DP 信宿，编码 LDAC）", all, "LDAC"},
		{"Headset Head Unit (HSP/HFP, codec MSBC)", []string{"SBC"}, ""}, // not SBC
		{"High Fidelity Duplex (A2DP Source/Sink, codec Opus 05 Duplex)", all, "Opus 05 Duplex"},
		{"High Fidelity Playback (BAP Sink, codec LC3)", all, "LC3"},
		{"High Fidelity Playback (A2DP Sink, codec Brand New)", all, ""},
		{"High Fidelity Playback (A2DP Sink)", all, ""},
		{"", all, ""},
	} {
		if got := codecFromDescription(tc.description, tc.candidates); got != tc.want {
			t.Errorf("%q -> %q, want %q", tc.description, got, tc.want)
		}
	}
}

// The bare "a2dp-sink" profile is named only when PipeWire's own data says
// which codec it is; otherwise it is left out instead of guessed.
func TestBaseProfileCodec(t *testing.T) {
	base := profile{Index: 131080, Name: "a2dp-sink", Sink: true, Available: "yes"}
	for _, tc := range []struct {
		name        string
		description string
		labels      map[int64]string
		current     int64
		devCodec    string
		nodeCodec   string
		want        string
	}{
		{"labels and description", "Wiedergabe (A2DP-Senke, Codec LDAC)", map[int64]string{8: "LDAC", 1: "SBC"}, 0, "", "", "ldac"},
		{"description only", "High Fidelity Playback (A2DP Sink, codec LDAC)", nil, 0, "", "", "ldac"},
		{"active, node names it", "Something untranslatable", nil, 131080, "", "vendor_x", "vendor_x"},
		{"active, device names it", "Something untranslatable", nil, 131080, "vendor_y", "", "vendor_y"},
		{"unknown codec with a label, active", "Playback (codec Shiny)", map[int64]string{40: "Shiny"}, 131080, "shiny", "", "shiny"},
		{"unknown codec, not active", "Playback (codec Shiny)", map[int64]string{40: "Shiny"}, 0, "shiny", "", ""},
		{"nothing to go on", "Something untranslatable", nil, 0, "ldac", "", ""},
	} {
		p := base
		p.Description = tc.description
		dev := &device{Profiles: []profile{p}, CodecLabels: tc.labels, Current: tc.current, Codec: tc.devCodec, Writable: true}
		var n *node
		if tc.nodeCodec != "" {
			n = &node{Codec: tc.nodeCodec}
		}
		got, _ := baseProfileCodec(dev, n, p)
		if got != tc.want {
			t.Errorf("%s: codec = %q, want %q", tc.name, got, tc.want)
		}
		choices := newGraph().choices(dev, n)
		if (len(choices) == 1) != (tc.want != "") {
			t.Errorf("%s: %d choices", tc.name, len(choices))
		}
	}
}

func TestUnknownCodecIsShownByPipeWiresWords(t *testing.T) {
	dev := &device{
		Writable:    true,
		Current:     131073,
		CodecLabels: map[int64]string{1: "SBC", 40: "Shiny"},
		Profiles: []profile{
			{Index: 131073, Name: "a2dp-sink-sbc", Description: "High Fidelity Playback (A2DP Sink, codec SBC)", Priority: 130, Sink: true},
			{Index: 131112, Name: "a2dp-sink-shiny_hd", Description: "High Fidelity Playback (A2DP Sink, codec Shiny)", Priority: 131, Sink: true},
			{Index: 131113, Name: "a2dp-sink-mystery", Description: "", Priority: 129, Sink: true},
			{Index: 131114, Name: "a2dp-sink-gone", Description: "", Priority: 140, Sink: true, Available: "no"},
			{Index: 196865, Name: "headset-head-unit", Description: "Headset Head Unit (HSP/HFP, codec MSBC)", Priority: 6, Sink: true, Source: true},
		},
	}
	info := newGraph().info(dev, &node{Codec: "sbc", Writable: true}, true)
	want := []core.BluetoothCodec{
		{ID: "shiny_hd", Label: "Shiny"}, // PipeWire's description
		{ID: "sbc", Label: "SBC", BitrateKbps: 328},
		{ID: "mystery", Label: "mystery"}, // nothing but the ID
	}
	if !reflect.DeepEqual(info.Available, want) {
		t.Errorf("available = %+v\nwant        %+v", info.Available, want)
	}
}

// LE Audio offers the same codec through a playback-only and a duplex
// profile; the playback-only one is used unless the duplex one is active.
func TestLEAudioProfiles(t *testing.T) {
	dev := &device{
		Writable: true,
		Current:  0,
		Profiles: []profile{
			{Index: 4<<16 | 0x200, Name: "bap-duplex", Description: "High Fidelity Duplex (BAP Source/Sink, codec LC3)", Priority: 513, Sink: true, Source: true},
			{Index: 5<<16 | 0x200, Name: "bap-sink", Description: "High Fidelity Playback (BAP Sink, codec LC3)", Priority: 513, Sink: true},
			{Index: 6<<16 | 0x200, Name: "bap-source", Description: "High Fidelity Input (BAP Source, codec LC3)", Priority: 513, Source: true},
		},
	}
	g := newGraph()
	choices := g.choices(dev, nil)
	if len(choices) != 1 || choices[0].codec.ID != "lc3" || choices[0].profile.Name != "bap-sink" {
		t.Fatalf("choices = %+v", choices)
	}
	dev.Current = 4<<16 | 0x200
	if c := g.choices(dev, nil); c[0].profile.Name != "bap-duplex" {
		t.Errorf("the active profile should be kept, got %s", c[0].profile.Name)
	}
}

func TestCodecTable(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range codecTable {
		if seen[c.id] {
			t.Errorf("%s listed twice", c.id)
		}
		seen[c.id] = true
		if c.label == "" || c.pwLabel == "" || c.kbps < 0 {
			t.Errorf("%s: incomplete entry %+v", c.id, c)
		}
	}
	for id, kbps := range map[string]int{"ldac": 990, "sbc": 328, "aptx": 352, "aptx_hd": 576} {
		if got := describeCodec(id, "").BitrateKbps; got != kbps {
			t.Errorf("%s = %d kbps, want %d", id, got, kbps)
		}
	}
	if got := describeCodec("future_codec", ""); got != (core.BluetoothCodec{ID: "future_codec", Label: "future_codec"}) {
		t.Errorf("unknown codec = %+v", got)
	}
}
