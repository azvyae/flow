# Test data

`pw-dump` output used by the parser and state tests. No Bluetooth headset was
connected to the machine these tests were written on, so the Bluetooth objects
come from a real dump somebody else posted and, for LDAC, from PipeWire's
source. User names, host names, a laptop model string and the headset's
address were replaced; nothing else was edited unless noted.

| File | What it is | Source |
|---|---|---|
| `desktop.json` | Core, an ALSA card, its speaker sink, and the BLE MIDI bridge node (`device.api = bluez5`, but not a headset). | Real `pw-dump` on the development machine: Ubuntu 26.04, PipeWire 1.6.2, WirePlumber 0.5.13. Four objects picked out of the full dump. |
| `headset-aac.json` | Core, BLE MIDI bridge, a headset (`bluez_card.…`) offering SBC, SBC-XQ and AAC, and its sink node playing AAC. Profile descriptions are in Portuguese. | Real `pw-dump` (PipeWire 1.6.8, WirePlumber 0.5.15) attached to PipeWire issue 5399, <https://gitlab.freedesktop.org/pipewire/pipewire/-/issues/5399>, file `pw-dump.txt`. Objects 0, 59, 70 and 71. |
| `headset-ldac.json` | The same headset as it would look with LDAC, aptX HD, aptX, AAC, SBC and SBC-XQ, playing LDAC at quality "auto". | **Synthetic.** `headset-aac.json` with the codec-dependent parts rewritten from PipeWire 1.6.2's source (see below). Never seen on a real device. |
| `monitor-stream.json` | The first eight arrays printed by `pw-dump --monitor`: the full dump, clients coming and going (`{"id": N, "info": null}` for a removed object), and a node whose `mute` was changed. | Real capture from a private, device-less PipeWire 1.6.2 daemon on the development machine while `pw-cli set-param` commands ran against it. |

## What was synthesised in `headset-ldac.json`

Taken from <https://gitlab.freedesktop.org/pipewire/pipewire> at tag `1.6.2`:

- `spa/plugins/bluez5/bluez5-device.c`
  - `build_profile()`: one profile per codec named `a2dp-sink-<codec>`, the
    preferred codec gets the bare name `a2dp-sink`, description
    `High Fidelity Playback (A2DP Sink, codec <description>)`, priority
    `128 + number of codecs - position`.
  - `get_index_from_profile()`: profile index `(2 << 16) | codec number` for
    A2DP, `(3 << 16) | codec number` for HSP/HFP.
  - `build_prop_info_codec()` and `build_props()`: the `bluetoothAudioCodec`
    PropInfo (`type` choice and `labels` number/description pairs) and Props.
- `spa/include/spa/param/bluetooth/audio.h`: codec numbers (SBC 1, SBC-XQ 2,
  AAC 4, aptX 6, aptX HD 7, LDAC 8).
- `spa/plugins/bluez5/a2dp-codec-ldac.c`, `codec_enum_props()`: the node's
  extra PropInfo `quality` ("LDAC quality", labels -1 auto, 0 hq, 1 sq, 2 mq)
  and the extra Props object `{"quality": -1}`.
- `spa/plugins/bluez5/media-sink.c`, `impl_node_enum_params()`: the codec's
  PropInfo and Props come after the sink's own (`latencyOffsetNsec`).

Params that depend on the codec and that Swara does not read (`EnumRoute`,
`Route`, `EnumFormat`, `Format`, `Latency`, `ProcessLatency`, `Tag`) were
emptied instead of invented.

The shape of the real AAC dump matches what the same source functions produce
for AAC, which is the evidence that the LDAC version is laid out correctly.
It is still not a capture: reading LDAC state, switching codecs and changing
the LDAC quality have never been tried with a real headset.
