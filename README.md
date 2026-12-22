# playback

![Tests](https://github.com/gotracker/playback/workflows/Tests/badge.svg)

## What is it?

It's an embeddable tracked music player written in Go.

## Why does this exist?

[Heucuva](https://github.com/heucuva/) needed to learn Go forever ago and figured this was a good way to do it. Also, the [Gotracker](https://github.com/gotracker/gotracker) project started growing into something more than just a command line player, so the rendering portion got ripped out and moved here.

## What does it play?

Files from/of the following formats/trackers:
* S3M - ScreamTracker 3
* MOD - Protracker/Fasttracker/Startrekker (_internally up-converted to S3M_)
* XM - Fasttracker II
* IT - Impulse Tracker

## What systems does it work on?

* Any, so long as you provide a way for the playback system to output its rendered content to somewhere useful.

## Requirements
* Go v1.18 or newer

## How does it work?

Not well, but it's good enough to play some moderately complex stuff.

## How do I use it?

Take a look at a few examples provided in the [internal/examples](internal/examples) folder. They will be able to show a start-to-finish example of the player, final stage mixing, and format conversion code in action.

`format.Load` and `format.LoadFromReader("", reader)` try each decoder in order. If none succeeds, a recognized file signature gives you that decoder's error. Unrecognized data returns `unsupported format`. To request a specific decoder, pass a hint such as `format.LoadFromReader("xm", reader)`.

An unhandled command returns an error with the format, zero-based order, row and channel, and the command bytes. Check `machine.NewMachine` for errors on the starting row and `Advance` or `Tick` for later rows. Set `UserSettings.IgnoreUnknownEffect` to `true` to skip just the unhandled command. That keeps the song playing, not necessarily the way its author intended.

For caller-owned stereo buffers, device callbacks and sample-timed gain or balance changes, see [pull rendering](mixing/STEREO.md#pull-rendering).

For instrument and group routing, shared effects, convolution and spatial output, see [audio buses](mixing/STEREO.md#audio-buses).

For an optional physical voice budget, generation-safe note actions and per-voice effect tails, see [voice pools and virtualization](mixing/STEREO.md#voice-pools-and-virtualization).

For optional worker threads with deterministic stereo, bus and premix output, see [parallel rendering](mixing/STEREO.md#parallel-rendering).

### Tracker audio settings

Set these fields on `player/machine/settings.UserSettings` before calling `machine.NewMachine`:

* `Resampler` sets the player's fallback PCM interpolation. Leave it nil for linear interpolation or the existing `CubicInterpolation` switch. Set it to `sampling.OpenMPTResampler()` for anti-aliased `SINC8LP`. `sampling.NewResampler` takes `Nearest` (0), `Linear` (1), `Cubic` (2), `SINC8LP` (3) or fixed `SINC8` (4) from `mixing/sampling`. The explicit choice takes precedence over `CubicInterpolation`.
* `Paula` defaults to `sampling.PaulaOff`. Eligible MODs can use `PaulaA500`, `PaulaA1200` or `PaulaUnfiltered`. `PaulaAuto` and `PaulaDesktop` select A1200. Generic numeric multichannel signatures, notes outside the Amiga range or seven or more LED transitions make a MOD ineligible. Ineligible songs keep the ordinary resampler.
* `MixProfile` overrides the song's pan law, not its sample preamp. MOD, S3M and native IT default to linear `panning.Compatible`. Legacy ModPlug IT files default to `panning.Original`, and saved OpenMPT mix levels take precedence over writer detection. XM selects by writer: for example, FastTracker II and OpenMPT from 1.22.07.19 use `panning.CompatibleFT2`. Its square-root gains leave 1/16 of the signal on the left at maximum right pan. `panning.SoftBalance` caps both gains at half level. `SoftPanning` only affects the legacy `panning.Original` profile. Use `panning.EqualPower` for the previous sine/cosine curve. These constants are in `mixing/panning`.
* `RawMODPeriods` plays original MOD periods, including slide starting pitches and tone-portamento targets. By default, the player uses the nearest table note: period 414 becomes 404. With this setting it stays 414. Native S3M pitch is unchanged.
* `SoundBlasterFilter` honors S3M flag `0x0020` for songs detected as Scream Tracker 3 Sound Blaster playback. It applies a 3,200 Hz two-pole Butterworth low-pass to the summed PCM once, before AdLib. The target is the [DOSBox Staging 0.82.0 Sound Blaster Pro 2 DAC filter](https://github.com/dosbox-staging/dosbox-staging/blob/v0.82.0/src/hardware/sblaster.cpp), evaluated at the output rate, not a simulation of the DAC resampler. GUS, MOD LED filtering and explicit host source-bus sends are separate. The flag has no effect by default.
* `OPL2Rhythm` enables S3M AdLib types 3 through 7: bass drum, snare, tom, cymbal and hi-hat. By default these patches are silent. If the song contains any of them, enabling this option selects native mono OPL2 even when `OpenMPTOPL3` is set. Six melodic voices remain available. The bass drum uses channel 6, the snare and hi-hat share channel 7, and the tom and cymbal share channel 8. Each pair shares pitch but has separate triggers and levels.
* `OpenMPTOPL3` selects 18 two-operator melodic voices with left, center and right routing. Opal runs at 49,716 Hz and the player resamples the stereo mix to the output rate. The default is native mono OPL2 with nine voices.
* `SongReverb` enables the GM Plate send by default. `SongReverbDepth` accepts 1 through 16; zero selects the default depth of 8. `S98` and `S99` override the send per channel, as do `X98` and `X99` in ModPlug and OpenMPT XM files. An active plugin destination takes priority. This send includes dry sound and is separate from the wet-only `mixing.Reverb` bus effect.

The IT loader applies sample preamp before shared effects. OpenMPT's saved `SPA.` overrides the IT header mixing volume, including when set to zero. `PMM.` selects the mix levels. Original, RC1 and RC2 use OpenMPT's channel-count attenuation at the default global preamp, independent of the number of sounding voices. Original and RC1 apply song global volume to samples; later modes apply it to the master. `SetMixingVolume` controls the output master separately. When consuming a premix, apply `MixerVolume` once and do not reapply the header volume.

Master-level IT global volume starts at the first row's value. Later changes ramp after shared effects, with the slower step limit for RC2. A premix fading to zero carries its audible prefix in the stems and uses `MixerVolume` of 1 for that block. The next silent block uses 0. Changing the output master alone does not start a song-volume ramp.

Loaded IT songs use 14-bit phase for linear interpolation and 24-bit fixed-point coefficients for the resonant voice filter. At exactly one source frame per output frame, the integer IT mixer rounds to the nearest sample unless pattern or sample vibrato is active. Silent resident voices keep advancing the sample cursor without feeding the filter once the gain ramp reaches zero. A legacy filter envelope can still process a fully open cutoff.

For ordinary tracker stereo, the IT mixer sums voice contributions with 27 fractional bits before converting each bus to floating point for effects. Workers use the same integer sums. `MixBuffer.Flatten` preserves low bits lost when gain products are stored in floating-point stems, provided the sample and its unity gain are unchanged. Each destination combines end-of-sample offsets at 512-frame block boundaries and at the end of the tick. The last offset decays to zero in integer steps.

With a tracker pan law, ordinary stereo output ramps left and right gains independently. Original mixes keep extra gain precision until after panning. At 44.1 kHz, attacks take 16 frames and cuts take 42. Continuous changes normally span a tick, up to 2048 frames. Explicit volume and pan commands can use the short ramp, even when repeating the same pan. The incoming command does not accelerate a continuing past note. Timed cuts and terminal zero-volume envelopes finish their release before the remaining sample offset decays. Custom routes, surround and non-stereo output use scalar gain smoothing.

Signed 16-bit PCM uses 32768 units per full-scale amplitude, rounds to nearest with ties toward positive infinity and clips to -32768 through 32767. This applies to both direct stereo and premix conversion, across formats.

The GM Plate runs for five seconds after the last active send, even if that send contained silence. It uses OpenMPT's SSE2 rounding on x86 and scalar rounding elsewhere. Both paths are implemented in Go.

Each PCM voice uses the first available setting: instrument `R...` (stored as `...R`), song `RSMP`, enabled Paula emulation for an eligible song, then the player fallback. The IT and XM loaders recognize these optional OpenMPT extensions, including 16-bit and 32-bit instrument values. Missing properties, mode 5 and invalid values inherit the next setting. Mode 0 explicitly selects nearest. When a new note changes instruments, continuing background notes keep their own interpolation.

`sampling.NewSINC8(0.97, sampling.Kaiser4T)` reproduces the fixed eight-tap default. Custom cutoff and window choices are local to the resampler. The other windows are `Hann`, `Hamming`, `BlackmanExact`, `Blackman3T61`, `Blackman3T67`, `Blackman4T92` and `Blackman4T74`. Only `SINC8LP` changes the low-pass response with playback speed.

Paula reconstructs sample changes at 3,546,895 Hz. With A500 or A1200, `E00` enables the 3,275 Hz LED stage inside the step response and `E01` disables it. The unfiltered model still reconstructs steps but ignores the LED. With Paula off, the existing output-rate LED filter remains available.

### Tracker formats

MOD supports `1CHN` through `9CHN`, `TDZ1` through `TDZ9`, two-digit `CH` and `CN` counts up to 99, and Startrekker `FLT4`, `FLT8`, `EXO4` and `EXO8`. XM accepts up to 192 channels, stores up to 4000 patterns and loads up to 255 instruments. XM order entries are still bytes.

S3M and XM support `Yxy` panbrello. S3M also supports `Pxy` slides, `S5x` waveform selection and internal MIDI filter macros (`SFx`, `Zxx` and command 28). XM restricts extended `X` commands by default outside ModPlug/OpenMPT files. `X1x` and `X2x` remain available in either mode.

Modern linear-slide IT files load as `layout.Song[period.Hertz]` with integer `C5Speed` frequencies and multiplicative slides. Legacy writers that used inverse periods retain `period.Amiga`, now backed by `uint32` so descending IT linear slides can exceed 65535. Other converters retain their format limits. Programmatically constructed `period.Linear` songs remain supported. The IT loader selects historical ModPlug pattern vibrato, sample auto-vibrato and ping-pong loop turns by writer version.

IT panning uses `uint16`: `XFF` sets 255, while volume-column pan 64 sets 256. Explicit pan takes precedence over the new instrument's default. Pan envelopes round to the tracker's 64-step scale before modulation. Older writers apply pitch-pan separation after the pan envelope and use the destination key during a glide. Legacy volume swing uses the pre-column note volume to calculate the offset, then applies it to the playing volume. Random volume and pan variation can make independent plays of the same file differ.

With `EnableNewNoteActions`, recognized ModPlug and OpenMPT instrument songs use 256 logical slots including foreground channels. This is independent of the physical voice budget. A past note can finish its cut in a free slot. If the outgoing note's base volume, channel volume or instrument gain is zero, the integer mixer keeps only the last sample's decaying offset. This also applies to `Continue` when positive volume swing made the foreground note audible. Older writers reset carried envelopes after release or fade; the integer mixer applies the first fade decrement on the tick the fade starts.

IT `Gxx` can start a note on an empty channel and preserves a simultaneous key-off, cut or fade. Where the instrument may change but the sample stays the same, the sample continues from its current position with the replacement envelopes. A permitted sample swap does not start an extra past note. The outgoing sample offset decays through its previous dry or echo route, including when the next note interrupts an existing decay. `SDx` shifts volume-column slides to the delayed onset. IT `Z7F` with zero resonance bypasses the resonant filter on a new note; mid-note it preserves the current response.

### IT plugins

IT instruments, channels and the master mix can feed saved slots. The pure-Go processors include DMO Echo, Chorus, Compressor, Distortion, modern and legacy Flanger, Gargle, I3DL2Reverb, ParamEq and WavesReverb, plus DigiBooster Pro Echo, SymMOD Echo and the OpenMPT LFO. Slot gain, dry ratio, mix mode, bypass and forward routing are separate from each effect's own controls. The new processors share state across sources in the same slot. DMO Echo retains separate histories for explicitly isolated host routes.

IT retains unavailable plugin records and their original one-based assignments. `UserSettings.MissingPlugin` receives each unavailable ID pair once per machine. Missing inserts pass dry PCM through; instruments with only an unavailable plugin stay silent. `machine.PluginControl.SetPluginParameter` uses a one-based slot and zero-based parameter index between render calls.

For VST2, supply a `plugin.VST2Host` in `UserSettings.VST2Host`. `ResolveVST2` receives the plugin ID pair, shell child and decoded library name. The host must explicitly approve the identity and return an instance factory. Playback never loads a binary from a song string. It restores the saved state, delivers events before processing and bypasses an instance on failure. When finished, call `Close()` on the player through `io.Closer` to release hosted instances. Closing twice is safe.

### MIDI and SysEx

IT MIDI macros can mix short messages and System Exclusive (SysEx) messages. Playback expands macro variables, calculates Roland checksums (`s`), and adds a missing final `F7`. For example, `F07Dz` with `Z25` sends `F0 7D 25 F7`. Smooth macros update the parameter and checksum each tick. Macros use the channel's assigned slot first, then the instrument's slot. OpenMPT's `F0 F0` and `F0 F1` commands stay internal.

For bidirectional SysEx, implement `plugin.VST2MIDI` on the approved `plugin.VST2Instance`. Playback calls `MIDIEvents` before `ProcessMIDI` instead of the short-only `Events` and `Process` methods. A `plugin.MIDIEvent` carries either a complete `SysEx` byte slice, including `F0` and `F7`, or a `Short` message with zero padding. Use the processing callback to return events to the next routed slot. Event batches and their payloads are borrowed for the call; copy anything you retain. Existing short-only hosts still receive short events and skip SysEx without truncating it.

OpenMPT MIDI Input Output slots (`VstP` / `MMID`) support saved initialization dumps and parameter macros. Internal output needs no device. For external ports, implement `plugin.MIDIHost` on the object supplied as `UserSettings.VST2Host`. `ResolveMIDI` receives the saved port IDs, names, timing settings and initial dump. Approve only trusted routes and return a factory for a `plugin.MIDIEndpoint`. Its `ProcessMIDI` receives outgoing events and can return incoming messages through the callback. Playback never opens hardware itself. Missing or denied endpoints use the missing-slot behavior above. Closing the player releases the endpoint.

### Transport and routing

`UserSettings.SlotHost` may supply approved processors per one-based slot,
including MIDI-only routes through `plugin.OpenMIDIRoute`. A MIDI-only slot
processes events and passes incoming audio unchanged to the next slot or
output. This applies to channel sends and master inserts in both stereo and
premix playback. Unlike [OpenMPT's MIDI Input Output plugin](https://github.com/OpenMPT/openmpt/blob/76762f7a777b91d7fccdc9cf8cba0a96ae1bef17/mptrack/plugins/MidiInOut.cpp#L359),
Playback preserves the dry mix even when that plugin is a master insert.
An explicit `InstrumentRoutes` entry still replaces that instrument's samples
with MIDI notes.
`plugin.SavedMIDIConfig` reads a saved MMID configuration without opening a
device. No approved host is required for internal MIDI output.

Implement `plugin.TransportReceiver` on a processor, approved endpoint or
`UserSettings.Transport.Observer` to receive frame position, audible position,
rate, block length, tempo, PPQ, bar and transport changes. Supply the outstanding
output frame count through `Transport.QueuedFrames`. `MIDIEvent.Offset` is a
zero-based frame offset in the current block. `Transport.DelayFrames` includes
the queued frame count and the supplied signed port latency, clamped at zero.
`RowsPerBeat`, `RowsPerMeasure` and `LegacyPPQ` select the musical time model.
`machine.TransportControl` supports pause, resume, seek, stop, end and external
tempo (zero releases tempo control). While following a clock, `plugin.Context.BPM`
reports the nearest whole BPM and `ExternalBPM` carries the exact tempo. With
no external clock, `BPM` reports the song BPM and `ExternalBPM` is zero.
The caller must also suspend ticking while paused. Drain stereo or premix tails
before ending the transport and closing the machine. During a drain, `Draining`
is true and PPQ advances by audio frames at the last tempo, not by tracker ticks.

## Bugs

### Known bugs and limitations

| Tags | Notes |
|------|-------|
| `it` | Hardware clock scheduling, device I/O and note cleanup belong to the host. GoTracker offers optional Windows routes. Seeking selects a row without replaying prior instrument and effect state. |
| `it` | **DMO Compressor:** At 48 kHz, every pre-delay setting from 0 to 4 ms produces the same two-frame delay. Playback keeps [OpenMPT's division of the read offset by 4096](https://github.com/OpenMPT/openmpt/blob/76762f7a777b91d7fccdc9cf8cba0a96ae1bef17/soundlib/plugins/dmo/Compressor.cpp#L88-L90) so transients in existing songs start at the same time as in OpenMPT. |
| `it` | **DMO WavesReverb:** At high sample rates such as 96 kHz, some reflections arrive earlier than their nominal delays suggest. Playback matches [OpenMPT's fixed buffers](https://github.com/OpenMPT/openmpt/blob/76762f7a777b91d7fccdc9cf8cba0a96ae1bef17/soundlib/plugins/dmo/WavesReverb.h#L42-L44) and [wraps delay indices](https://github.com/OpenMPT/openmpt/blob/76762f7a777b91d7fccdc9cf8cba0a96ae1bef17/soundlib/plugins/dmo/WavesReverb.cpp#L49-L54) at 4096 comb frames and 1024 all-pass frames. Larger buffers would change the sound of existing songs at those rates. |

### Unknown bugs

* There are many, we're sure.

## Further reading

Take a look at the fmoddoc2 documentation that the folks at FireLight studios released forever ago - it has great info how how to make a mod player, upgrade it to an s3m player, and then dork around with the internals a bit.
