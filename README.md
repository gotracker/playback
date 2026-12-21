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

* `RawMODPeriods` plays original MOD periods, including slide starting pitches and tone-portamento targets. By default, the player uses the nearest table note: period 414 becomes 404. With this setting it stays 414. Native S3M pitch is unchanged.
* `SoundBlasterFilter` honors S3M flag `0x0020` for songs detected as Scream Tracker 3 Sound Blaster playback. It applies a 3,200 Hz two-pole Butterworth low-pass to the summed PCM once, before AdLib. The target is the [DOSBox Staging 0.82.0 Sound Blaster Pro 2 DAC filter](https://github.com/dosbox-staging/dosbox-staging/blob/v0.82.0/src/hardware/sblaster.cpp), evaluated at the output rate, not a simulation of the DAC resampler. GUS, MOD LED filtering and explicit host source-bus sends are separate. The flag has no effect by default.
* `OPL2Rhythm` enables S3M AdLib types 3 through 7: bass drum, snare, tom, cymbal and hi-hat. By default these patches are silent. If the song contains any of them, enabling this option selects native mono OPL2 even when `OpenMPTOPL3` is set. Six melodic voices remain available. The bass drum uses channel 6, the snare and hi-hat share channel 7, and the tom and cymbal share channel 8. Each pair shares pitch but has separate triggers and levels.
* `OpenMPTOPL3` selects 18 two-operator melodic voices with left, center and right routing. Opal runs at 49,716 Hz and the player resamples the stereo mix to the output rate. The default is native mono OPL2 with nine voices.
* `SongReverb` enables the GM Plate send by default. `SongReverbDepth` accepts 1 through 16; zero selects the default depth of 8. `S98` and `S99` override the send per channel, as do `X98` and `X99` in ModPlug and OpenMPT XM files. An active plugin destination takes priority. This send includes dry sound and is separate from the wet-only `mixing.Reverb` bus effect.

The GM Plate runs for five seconds after the last active send, even if that send contained silence. It uses OpenMPT's SSE2 rounding on x86 and scalar rounding elsewhere. Both paths are implemented in Go.

IT files can route DMO Echo from instruments, channels, or the master mix. A master slot takes the current mix, including the song reverb return, and combines it with any explicit sends to that slot. Saved gain, dry ratio, mix mode, bypass, and forward routing apply separately from Echo's own wet/dry setting. `Z7F` with zero resonance bypasses the IT resonant filter on a new note; mid-note it preserves the current response.

## Bugs

### Known bugs and limitations

| Tags | Notes |
|------|-------|
| `mod` `loader` | Not every MOD signature is recognized. `4CHN` and `6CHN` work, but apparently `5CHN` was asking too much. Startrekker's `FLT4` and `FLT8` are recognized; `EXO4` and `EXO8` aren't. |
| `mod` | `E00` and `E01` switch the 3275 Hz LED filter on and off. It runs at the output rate, not inside a clocked Amiga Paula resampler. |
| `s3m` | `Pxy` panning slides are ignored. `Yxy` panbrello and `Zxx` MIDI macros are unhandled. |
| `xm` `loader` | The loader rejects XMs with more than 32 channels, 256 patterns or 128 instruments. |
| `xm` | `X98` and `X99` control reverb in recognized ModPlug/OpenMPT files, but `Yxy` panbrello and `X5x` waveform selection are unhandled. |
| `it` | Of the plugins saved in an IT file, only DMO Echo runs. If a VST instrument supplies the bass, you're getting the bass-free mix. |
| `mixing` | PCM playback uses linear interpolation by default or four-point cubic interpolation with `UserSettings.CubicInterpolation`. Neither is OpenMPT's anti-aliased sinc resampler, so pitching samples up can introduce aliasing. |
| `mixing` | Stereo panning uses a sine/cosine curve. The same pan setting can give different left and right levels than in FastTracker II or OpenMPT. |

### Unknown bugs

* There are many, we're sure.

## Further reading

Take a look at the fmoddoc2 documentation that the folks at FireLight studios released forever ago - it has great info how how to make a mod player, upgrade it to an s3m player, and then dork around with the internals a bit.
