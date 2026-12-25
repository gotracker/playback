# playback

![Tests](https://github.com/gotracker/playback/workflows/Tests/badge.svg)

## What is it?

It's an embeddable tracked music player written in Go.

## Why does this exist?

[Heucuva](https://github.com/heucuva/) needed to learn Go forever ago and figured this was a good way to do it. Also, the [Gotracker](https://github.com/gotracker/gotracker) project started growing into something more than just a command line player, so the rendering portion got ripped out and moved here.

## What does it play?

Files from/of the following formats/trackers:
* S3M - ScreamTracker 3
* MOD - ProTracker, FastTracker, Startrekker, NoiseTracker and Mod's Grave (WOW)
* M15 / STK - 15-sample Soundtracker
* XM - FastTracker II, including OggMod samples (`oxm`)
* IT - Impulse Tracker modules and projects (`itp`)
* MPTM - OpenMPT modules with supported sequences, parameter controls and tunings

Playback also imports these formats into its tracker engines:

| Family | Formats and reader hints |
| --- | --- |
| FM and mixed PCM/FM | Composer 667 (`667`), CDFM Composer 670 (`c67`), FM Tracker (`fmt`) |
| Compressed modules | Un4seen MO3 (`mo3`), Galaxy Sound System (`am`, `amff`, `j2b`) |
| Apple IIgs | SoundSmith (`ss`), MegaTracker (`mtp`) |
| Shared suffixes | ASYLUM (`amf`), DSMI (`amf`, `dmf`), X-Tracker (`dmf`), Extreme's Tracker and Velvet Studio (`ams`), DSIK and Dynamic Studio (`dsm`), Epic MASI and PSM16 (`psm`) |
| MOD relatives | SoundTracker 2.6 and Ice Tracker (`st26`, `ice`), SoundFX and MultiMedia Sound (`sfx`, `sfx2`, `mms`), TCB Tracker (`tcb`, `mod`), ChipTracker (`mod`), NoiseRunner (`nru`), UNIC (`unic`), ProTracker 3.6 (`pt36`) |
| Amiga and Atari | Future Composer (`fc`, `fc13`, `fc14`, `smod`), Graoumf Tracker (`gtk`, `gt2`), OctaMED and MED Soundstudio (`med`), DigiBooster (`digi`) and Pro (`dbm`), Oktalyzer (`okt`), Digital Tracker (`dtm`), Symphonie (`symmod`), Soundtracker Pro II (`stp`), Face The Music (`ftm`) |
| PC trackers | Scream Tracker 2 (`stm`), STMIK (`stx`), MultiTracker (`mtm`), Digitrakker (`mdl`), Farandole Composer (`far`), PolyTracker (`ptm`), UltraTracker (`ult`), MadTracker 2 (`mt2`), General Digital Music (`gdm`), Imago Orpheus (`imf`), Disorder Tracker 2 (`plm`), Composer and UNIS 669 (`669`), Real Tracker 2 (`rtm`), Chuck Biscuits / Black Artist (`cba`), EasyTrax (`etx`) |
| Other formats | Karl Morton (`mus`), Digital Symphony (`dsym`), Astroidea XMF (`xmf`), Puma Tracker (`puma`), Game Music Creator (`gmc`), Images Music System (`ims`) |

The `fst` hint selects ProTracker's MOD reader. `nst` and `wow` request
validated NoiseTracker and eight-channel WOW layouts. Automatic detection
also recognizes these layouts in files named `.mod`.

## What systems does it work on?

* Any, so long as you provide a way for the playback system to output its rendered content to somewhere useful.

## Requirements
* Go v1.18 or newer

## How does it work?

Not well, but it's good enough to play some moderately complex stuff.

## How do I use it?

Take a look at a few examples provided in the [internal/examples](internal/examples) folder. They will be able to show a start-to-finish example of the player, final stage mixing, and format conversion code in action.

`format.Load` and `format.LoadFromReader("", reader)` select candidate readers
by content, even for a renamed file. A hint such as `.AmF` limits the search
to the corresponding readers. If none succeeds, a recognized signature gives
you that decoder's error. Unrecognized data returns `unsupported format`.

### Subsongs and companion files

Import `github.com/gotracker/playback/player/feature` to select a zero-based
subsong in MASI, MED, DBM, Karl Morton MUS or MPTM. Without a selection, MPTM
uses the saved sequence and the other formats play the first subsong.

```go
data, loader, err := format.Load("collection.med", feature.Sequence{Index: 1})
```

ITP instruments and SoundSmith or MegaTracker sample banks require an
explicit `feature.ResourceResolver`. Neither loading a path nor loading a
stream grants access to neighboring files. Companion names come from the
song and may be absolute or contain parent directories. Match them against
approved resources rather than passing them directly to `os.Open`.

```go
bank := map[string][]byte{"DOC.DATA": bankBytes}
resources := feature.ResourceResolver{
		ModuleName: "song.ss",
		Open: func(name string) (io.ReadCloser, error) {
				raw, ok := bank[name]
				if !ok {
						return nil, fs.ErrNotExist
				}
				return io.NopCloser(bytes.NewReader(raw)), nil
		},
}
data, loader, err := format.LoadFromReader("ss", reader, resources)
```

The example uses `bytes`, `io` and `io/fs`. The resolver closes each returned
stream. `ModuleName` enables bank names derived from the song name. The
Apple IIgs readers also try `DOC.DATA` and individual ASIF instruments.
ITP accepts ITI, ITS and 8- or 16-bit PCM WAVE resources. Use `errors.Is(err,
fs.ErrNotExist)` to detect missing resources.

### Import limits

Imports preserve the playable arrangement within the target engine's
pattern, instrument and sample limits. Some commands are translated to the
nearest supported effect. A successful import does not imply support for
every editor extension, script or external device. In particular:

* Composer 667 uses both OPL3 banks by default on FM-capable platforms. An
	explicitly selected hardware profile can impose a lower voice limit.
* OggMod limits decoded sample data to 64 MiB per sample and 256 MiB per
	bank. Chained Vorbis streams are not supported.
* MO3 imports tracker events and sample banks, not saved plugin extensions.
	ITP does not restore external plugins or XI and PAT instruments.
* Encrypted MASI, packed STX samples, MED ADPCM and DBM MPEG banks are not
	supported. GT2, MT2 and Symphonie require embedded samples. MT2 plugin
	automation and Symphonie DSP automation are not rendered.
* Future Composer expands programs with a bounded tick count. Face The Music
	uses embedded samples and supports a subset of its scripting commands.

### OpenMPT modules

Use the `mptm` hint or automatic detection. The loader recognizes legacy `tpm.`
headers and IT-compatible `IMPM` modules with an MPTM extension directory.
Ordinary IT files with OpenMPT song properties still use the IT loader.
Loading selects the saved sequence by default. To select a different sequence,
import `github.com/gotracker/playback/format/it/feature` as `itFeature` and pass
the zero-based index at load time:

```go
data, loader, err := format.LoadFromReader("mptm", reader, itFeature.Sequence{Index: 0})
```

The selected sequence supplies the order list, restart position, speed and
tempo. Extended `PC` and `PCS` cells set or slide a plugin parameter without
playing a note. A smooth change needs a readable starting value or a previous
parameter write. Instrument tunings can use explicit ratios, repeating groups
or geometric scales in frequency-based playback. Notes and arpeggios use the
assigned tuning. Portamento, vibrato and `S2x` finetune commands on a tuned
instrument report playback errors. Tuned instruments with sample auto-vibrato or active pitch
envelopes are rejected at load time. Enabling a tuned pitch envelope during
playback also reports an error. Filter envelopes remain supported.

The loader supports early `tpm.` versions `0x888` and `0x889` without legacy
tuning blocks and serialized versions `0x88D` through `0x891`. All stored
sequences must refer to valid patterns. Unsupported versions, incomplete extensions,
unresolved tuning names, instrument sample mappings above 255 and pattern-specific
timing overrides report errors. The loader rejects external, FM and 8-bit ADPCM
samples and nonempty samples marked as having no data. Sequences use
1 through 255 ticks per row and at most 256 orders. The loader supports up to
64 channels and 254 stored patterns (indices 0 through 253), each with at most
256 rows. The pattern limits include unused patterns.

The sample table has a 256 MiB limit. Each entry counts separately, even when
samples share data, using the larger of its stored size and decoded PCM size.
Instrument conversions have a separate 256 MiB limit. Each conversion counts
the larger of the decoded buffer and the final enabled conversion's output
buffer, including repeated conversions of the same sample. Reusing unchanged
mono PCM costs no conversion bytes. Unsupported extended data is not
played as a plain IT approximation.

### Playback options

An unhandled command returns an error with the format, zero-based order, row and channel, and the command bytes. Check `machine.NewMachine` for errors on the starting row and `Advance` or `Tick` for later rows. Set `UserSettings.IgnoreUnknownEffect` to `true` to skip just the unhandled command. That keeps the song playing, not necessarily the way its author intended.

For caller-owned stereo buffers, device callbacks and sample-timed gain or balance changes, see [pull rendering](mixing/STEREO.md#pull-rendering).

For instrument and group routing, shared effects, convolution and spatial output, see [audio buses](mixing/STEREO.md#audio-buses).

For an optional physical voice budget, generation-safe note actions and per-voice effect tails, see [voice pools and virtualization](mixing/STEREO.md#voice-pools-and-virtualization).

For optional worker threads with deterministic stereo, bus and premix output, see [parallel rendering](mixing/STEREO.md#parallel-rendering).

### Tracker audio settings

`player/sampler.Sampler.RenderPeriodFrames` sets the host read period for integer sample-end mixing. Zero leaves the render uninterrupted across host reads. For a 50 ms period, use `SampleRate / 20`. This does not change the number of frames in a tracker tick.

Set these fields on `player/machine/settings.UserSettings` before calling `machine.NewMachine`:

```go
user := settings.UserSettings{
	Player:   settings.PlayerST321,
	Platform: settings.PlatformA500,
}
player, err := machine.NewMachine(songData, user)
```

`Player` supplies tracker defaults independently of `Platform`. Available
tracker choices include `PlayerPT2`, `PlayerST321`, `PlayerFT210`,
`PlayerIT212` and `PlayerIT214`. Hardware choices include `PlatformA500`,
`PlatformA1200`, `PlatformSBPro1`, `PlatformSBPro2`, `PlatformSB16` and
the native card targets below.
The zero values keep the library defaults. To customize individual defaults,
call `user.ApplyPlayerDefaults()` and `user.ApplyPlatformDefaults()` in that
order, then set overrides. `NewMachine` applies any unresolved defaults
to its own copy of the settings.

#### Player construction

`settings.Player.App()` selects a `PlayerApp`. Its defaults and song
preparation run before the format's typed machine factory. `NewPlayback`
builds the clock, optional channel routing and voice renderer, gain policy and FM slot factory
for one machine. The platform supplies the DAC, hardware limits and output
filter. The format still supplies its period converter, voice and instrument
filter factories, channel memory and effect rules.

To add a player, embed `defaultApp` in the settings package, implement its
defaults and override only the preparation or construction methods it needs.
Register the selection in `Player.App()`. A nil `Renderer` uses the shared
voice mixer; the tick clock and gain policy work independently of that choice.
Keep stateful components private to one playback. A renderer that consumes
the card DAC must leave the shared output DAC unset. `render.AudioOutput`
processes summed PCM before FM, with the same stage order for direct stereo
and premix.

#### Cross-format playback

`Player` and `Platform` are independent of the loaded format. For example,
`PlayerPT2` with `PlatformSB16` on XM uses nearest-neighbor sampling when
no instrument, song or explicit interpolation setting takes precedence.
Paula targets retain their own sample conversion. Raw periods are MOD-only.

`PlayerPT2` and `PlayerPT23D` set `Playback.ChannelPan` for all formats.
Source channels follow a repeating left, right, right, left pattern. Each
voice keeps its source channel's position, including IT background notes.
Stereo samples are folded to mono per voice. Song pan, pan envelopes and
surround do not change the route. Output separation and mono hardware
still apply. Other players leave `ChannelPan` nil for format-controlled pan.

`PlayerST321` with `PlatformESS` on IT uses the ST3 tick clock at the card's
rate and immediate volume changes. Non-S3M files retain the shared voice
mixer, including IT background notes and filters. The dedicated ST3 driver
requires native S3M channel assignments and a master-volume header.

#### Release-specific playback

Select a player separately from the writer recorded in the file. The
selectors describe specific replay features, not every difference between
releases. The unversioned library default still follows song metadata.

- `PlayerPT23D` uses PAL CIA timing. `PlayerFT206` and `PlayerFT209` keep
	fractional tick samples, with immediate volume changes in the earlier mode.
- `PlayerST300`, `PlayerST301`, `PlayerST303` and `PlayerST320` select early
	slide, offset, AdLib and pan rules on a private S3M channel copy.
- `PlayerIT106`, `PlayerIT200`, `PlayerIT204`, `PlayerIT207` and `PlayerIT210`
	gate high offsets, swing, tempo slides and volume-column commands.
	`PlayerIT214P3` enables filter macros and `PlayerIT214P5` also permits
	instrument filter controls. The original 2.12 and 2.14 presets remain.
- OpenMPT song features include versioned IT portamento and S3M sample-offset
	and AdLib behavior for 1.20, 1.26, 1.30 and 1.32.

On A500 and A1200 targets the IT and XM samplers also use per-voice Paula
conversion. Outside the dedicated ST3 path the Sound Blaster Pro models use
8-bit stereo at 1 MHz / 46, and the SB16 uses 16-bit stereo at 44100 Hz.

#### Scream Tracker 3

On native S3M songs, `PlayerST321` uses private channel assignments and ST3
effect handling. Its legacy mixer uses 16.16 sample steps, integer voice
levels and an 8-bit master-volume table. On Amiga hardware this models a
hypothetical port: up to 16 PCM assignments feed two Paula outputs at PAL
period 161. Set `UseHardwareLimits` to play the first four enabled PCM
assignments directly instead, routed left, right, right, left. Neither
Amiga mode enables AdLib. Converted MODs retain their own playback path.

On Sound Blaster Pro and SB16, ST3 uses 22,000 or 43,478 Hz for stereo or mono
pitch calculations and a DSP byte clock of 1,000,000/23 Hz. AdLib is
mixed separately. `SBProStereo` decodes stereo bytes as pairs on the Pro
cards. It defaults off on SB16, which plays them sequentially in mono.

#### Card racks and speaker output

`settings.UserSettings.Cards` selects up to eight independent emulated
devices on a single tracker timeline. The first card supplies tracker timing.
Each card has its own DAC, renderer, built-in effects, and supported FM state.
`CardMap` is an optional list of one-based card numbers in tracker channel
order. Unspecified entries cycle through the rack. For PT2 with four mono
cards the default cycle is `1, 2, 4, 3` (clockwise). Past notes retain their
card. `ConfigureCard` can override device defaults on a private settings copy.

```go
user := settings.UserSettings{
	Player:  settings.PlayerST321,
	Cards:   []settings.Platform{settings.PlatformGUS, settings.PlatformSB16},
	CardMap: []int{1, 1, 2, 2},
}
engine, err := machine.NewMachine(songData, user)
if err != nil {
	return err
}
out := sampler.NewSampler(48000, mixing.SpeakerCount("5.1"), 1, nil)
out.OnSpeakers = func(row render.RowRender, samples []volume.Volume) {
	consume(row, samples)
}
return engine.Tick(out)
```

`OnSpeakers` receives borrowed, interleaved samples synchronously. Consume or
copy them before returning. Leave `Stereo`, `OnStereo` and `OnGenerate` nil.
Use 1, 2, 4, 6 or 8 channels. `Headphones` enables crossfeed on two channels;
`BassFeed` enables a 120 Hz low-pass LFE send on six or eight. The optional
`DrainSpeakers(*sampler.Sampler) (int, error)` method emits one tail block and
returns its frame count, or zero when done. `mixing.SpeakerMask` gives the
Windows speaker mask. Six-channel order is FL, FR, FC, LFE, BL, BR. Eight
adds SL, SR. Quad omits FC and LFE.

The matrix compiles nonzero routes when the output configuration changes.
The rack mixes cards serially. Built-in effects have independent histories;
external hosts remain on the first card. A direct stereo bus graph cannot be
shared across a rack. Ordinary single-card stereo and premix callers can keep
their existing output paths.

#### Native card targets

```go
user := settings.UserSettings{
	Player:   settings.PlayerST321,
	Platform: settings.PlatformGUS,
}
engine, err := machine.NewMachine(songData, user)
```

| `settings.Platform` value | PCM path | FM path |
| --- | --- | --- |
| `PlatformGUS`, `PlatformGUSMax` | GF1 stereo, 617400 Hz divided by 14 to 32 voices | None |
| `PlatformGUSPnP` | InterWave stereo, 44100 Hz with sample RAM | None |
| `PlatformPAS`, `PlatformPAS16` | Pro AudioSpectrum, 44100 Hz stereo, 8 and 16 bits respectively | Dual OPL2 and OPL3 respectively |
| `PlatformSB1`, `PlatformSB2` | 8-bit mono, 1 MHz divided by 46 and 23 respectively | OPL2 |
| `PlatformAWE32`, `PlatformAWE64` | 44100 Hz 16-bit stereo | OPL3, approximating CQM on AWE64 |
| `PlatformES488` | ESS ES488, 12-bit mono (44100 Hz assumed) | External OPL2 |
| `PlatformES688` | ESS ES688, 44100 Hz 16-bit stereo | External OPL3 |
| `PlatformES1488` | ESS ES1488, assumed ES488 mono PCM path | OPL3 approximation of stereo ESFM |
| `PlatformESS` | ESS ES1688, 44100 Hz 16-bit stereo | OPL3 approximation of ESFM |
| `PlatformES1868` | ESS ES1868, 795444 / 18 Hz 16-bit stereo | OPL3 approximation of ESFM |
| `PlatformES1869` | ESS ES1869 and Solo-1, 48000 Hz 16-bit stereo | OPL3 approximation of ESFM |
| `PlatformES1968` | ESS Maestro and Allegro, native 48000 Hz 16-bit stereo | None; no driver FM emulation |
| `PlatformAdLib`, `PlatformAdLibGold` | No PCM on AdLib; Gold uses 44100 Hz 12-bit stereo | OPL2 and OPL3 respectively |
| `PlatformWSS`, `PlatformCrystal` | 48000 Hz 16-bit stereo | OPL3-equipped variants |
| `PlatformSoundscape` | Ensoniq Soundscape S-2000, 48000 Hz 16-bit stereo | OPL2 approximation of AdLib support |
| `PlatformCovox`, `PlatformDisney` | 8-bit mono, software-timed 22050 Hz and fixed 7000 Hz respectively | None |

`PlatformES1868` uses the older AudioDrive divider nearest to 44100 Hz.
`PlatformESS` retains its nominal 44100 Hz clock. `PlatformES1869` uses
the newer 48000 Hz setting. Spatial effects and native ESFM synthesis
are not modeled.

`PlayerST321` mixes native S3Ms at the selected card clock before output
conversion. The GUS family defaults to linear interpolation, nine fractional
pitch bits, 16 balance positions, header panning and `S8x`. ST3.10 and later
use the S3M UltraClick voice count, clamped to 14 through 32. Earlier writers,
other writers and a zero count use 16. MAX uses the same GF1 path as Classic.
The ST3 player still addresses up to 16 PCM slots; the oscillator count
controls the GF1 clock, not the number of S3M channels. In a rack, each GF1
instead counts its assigned enabled PCM channels, clamped to 14 through 32.
With hardware limits enabled, each GUS has its own 32-voice budget, and
`VoiceBudget.MaxPhysical` still caps the entire rack.

Other players keep their own voice mixing and timing. GF1 uses the configured
channel count subject to the physical voice budget and the same 14 to 32
range. `UseHardwareLimits` caps that budget at 32 on all three GUS targets;
a smaller `VoiceBudget.MaxPhysical` wins. The shared renderer converts summed
PCM to the card rate and precision before adding FM. Both stereo and premix
output retain the caller's rate. The card stage combines software voices into
one PCM stem. Cards without FM leave AdLib parts silent.

These are tracker playback models. Native ports do not use a board's SB
compatibility mode. They do not model analog electronics, GF1 sample RAM
allocation or voice stealing, EMU8000 sound banks or Soundscape OTTO firmware.

Other playback settings:

* `ITAllSubsongs` continues IT playback at unplayed orders when `SongLoopCount` is zero. Each subsong starts with fresh channels and the song's initial speed, tempo and global volume. Shared effects and the render period keep running. Leave it false for a single selection. Starting at a later IT order accounts for earlier jumps and pattern breaks when detecting returns; it does not replay earlier audio or restore all effect state.
* `Resampler` sets the player's fallback PCM interpolation. Leave it nil for linear interpolation or the existing `CubicInterpolation` switch. Set it to `sampling.OpenMPTResampler()` for anti-aliased `SINC8LP`. `sampling.NewResampler` takes `Nearest` (0), `Linear` (1), `Cubic` (2), `SINC8LP` (3) or fixed `SINC8` (4) from `mixing/sampling`. The explicit choice takes precedence over `CubicInterpolation`.
* `Paula` defaults to `sampling.PaulaOff`. Eligible MODs can use `PaulaA500`, `PaulaA1200` or `PaulaUnfiltered`. `PaulaAuto` and `PaulaDesktop` select A1200. Generic numeric multichannel signatures, notes outside the Amiga range or seven or more LED transitions make a MOD ineligible. Ineligible songs keep the ordinary resampler.
* `MixProfile` overrides the song's pan law, not its sample preamp. MOD, S3M and native IT default to linear `panning.Compatible`. Legacy ModPlug IT files default to `panning.Original`, and saved OpenMPT mix levels take precedence over writer detection. XM selects by writer: for example, FastTracker II and OpenMPT from 1.22.07.19 use `panning.CompatibleFT2`. Its square-root gains leave 1/16 of the signal on the left at maximum right pan. `panning.SoftBalance` caps both gains at half level. `SoftPanning` only affects the legacy `panning.Original` profile. Use `panning.EqualPower` for the previous sine/cosine curve. These constants are in `mixing/panning`.
* `RawMODPeriods` plays original MOD periods, including slide starting pitches and tone-portamento targets. By default, the player uses the nearest table note: period 414 becomes 404. With this setting it stays 414. Native S3M pitch is unchanged.
* `SoundBlasterFilter` honors S3M flag `0x0020` for songs detected as Scream Tracker 3 Sound Blaster playback. It applies a 3,200 Hz two-pole Butterworth low-pass to the summed PCM once, before AdLib. The target is the [DOSBox Staging 0.82.0 Sound Blaster Pro 2 DAC filter](https://github.com/dosbox-staging/dosbox-staging/blob/v0.82.0/src/hardware/sblaster.cpp), evaluated at the output rate, not a simulation of the DAC resampler. GUS, MOD LED filtering and explicit host source-bus sends are separate. The flag has no effect by default.
* `OPL2Rhythm` enables S3M AdLib types 3 through 7: bass drum, snare, tom, cymbal and hi-hat. By default these patches are silent. If the song contains any of them, enabling this option selects native mono OPL2 even when `OpenMPTOPL3` is set. Six melodic voices remain available. The bass drum uses channel 6, the snare and hi-hat share channel 7, and the tom and cymbal share channel 8. Each pair shares pitch but has separate triggers and levels.
* `DualOPL2` selects two native OPL2 chips for Sound Blaster Pro 1.0 playback. Left and right each have nine melodic slots. A centered note uses one slot on each chip. This mode takes precedence over `OpenMPTOPL3`; active OPL2 percussion takes precedence over both. The PCM filter is independent of FM synthesis.
* `OpenMPTOPL3` selects 18 two-operator melodic voices with left, center and right routing. Opal runs at 49,716 Hz and the player resamples the stereo mix to the output rate. The default is native mono OPL2 with nine voices.
* `SongReverb` enables the GM Plate send by default. `SongReverbDepth` accepts 1 through 16; zero selects the default depth of 8. `S98` and `S99` override the send per channel, as do `X98` and `X99` in ModPlug and OpenMPT XM files. An active plugin destination takes priority. This send includes dry sound and is separate from the wet-only `mixing.Reverb` bus effect.

The IT loader applies sample preamp before shared effects. In OpenMPT songs, a saved `SPA.` value overrides the IT header mixing volume, including when set to zero. `PMM.` selects the mix levels. At the default global preamp, Original, RC1 and RC2 attenuate the mix based on the song's channel count, independent of the number of sounding voices. Original and RC1 apply song global volume to samples; later modes apply it to the master. `SetMixingVolume` controls the output master separately. When consuming a premix, apply `MixerVolume` once and do not reapply the header volume.

Master-level IT global volume starts at the first row's value. Later changes ramp after shared effects, with the slower step limit for RC2. A premix fading to zero carries its audible prefix in the stems and uses `MixerVolume` of 1 for that block. The next silent block uses 0. Changing the output master alone does not start a song-volume ramp.

Loaded IT songs use 14-bit phase for linear interpolation and 24-bit fixed-point coefficients for the resonant voice filter. At exactly one source frame per output frame, the integer IT mixer rounds to the nearest sample unless pattern or sample vibrato is active. Silent resident voices keep advancing the sample cursor without feeding the filter once the gain ramp reaches zero. A legacy filter envelope can still process a fully open cutoff.

For ordinary tracker stereo, the IT mixer sums voice contributions with 27 fractional bits before converting each bus to floating point for effects. Workers use the same integer sums. `MixBuffer.Flatten` preserves low bits lost when gain products are stored in floating-point stems, provided the sample and its unity gain are unchanged. Each destination combines end-of-sample offsets at 512-frame block boundaries and at the end of the tick. The last offset decays to zero in integer steps.

With a tracker pan law, ordinary stereo output ramps left and right gains independently. Original mixes keep extra gain precision until after panning. At 44.1 kHz, attacks take 16 frames and cuts take 42. Continuous changes normally span a tick, up to 2048 frames. Explicit volume and pan commands can use the short ramp, even when repeating the same pan. The incoming command does not accelerate a continuing past note. Timed cuts and terminal zero-volume envelopes finish their release before the remaining sample offset decays. Custom routes, surround and non-stereo output use scalar gain smoothing.

Signed 16-bit PCM uses 32768 units per full-scale amplitude, rounds to nearest with ties toward positive infinity and clips to -32768 through 32767. This applies to both direct stereo and premix conversion, across formats.

The GM Plate runs for five seconds after the last active send, even if that send contained silence. It uses SSE2 rounding on x86 and scalar rounding elsewhere. Both paths are implemented in Go.

Each PCM voice uses the first available setting: instrument `R...` (stored as `...R`), song `RSMP`, enabled Paula emulation for an eligible song, then the player fallback. The IT and XM loaders recognize these optional OpenMPT extensions, including 16-bit and 32-bit instrument values. Missing properties, mode 5 and invalid values inherit the next setting. Mode 0 explicitly selects nearest. When a new note changes instruments, continuing background notes keep their own interpolation.

`sampling.NewSINC8(0.97, sampling.Kaiser4T)` reproduces the fixed eight-tap default. Custom cutoff and window choices are local to the resampler. The other windows are `Hann`, `Hamming`, `BlackmanExact`, `Blackman3T61`, `Blackman3T67`, `Blackman4T92` and `Blackman4T74`. Only `SINC8LP` changes the low-pass response with playback speed.

Paula reconstructs sample changes at 3,546,895 Hz. With A500 or A1200, `E00` enables the 3,275 Hz LED stage inside the step response and `E01` disables it. The unfiltered model still reconstructs steps but ignores the LED. With Paula off, the existing output-rate LED filter remains available.

### Tracker formats

MOD supports standalone four-channel `M.K.`, `M!K!`, `PATT`, `NSMS` and `LARD` files, `1CHN` through `9CHN`, `TDZ1` through `TDZ9`, two-digit `CH` and `CN` counts up to 99, and Startrekker `FLT4`, `FLT8`, `EXO4` and `EXO8`. XM accepts up to 192 channels, stores up to 4000 patterns and loads up to 255 instruments. XM order entries are still bytes.

For unsigned 15-sample Soundtracker songs, use `m15`, `stk` or automatic detection. The loader checks the short header, four-channel patterns and sample bank together. It interprets the header tempo separately from restart position and starts looped samples at their byte offset. Early `1xy` arpeggios and `2xy` slides use the original commands unless later Soundtracker effects indicate a newer dialect.

Pass a reader ending at the MOD module boundary. For a module embedded in a larger file, use `format.LoadFromReader("mod", io.NewSectionReader(file, offset, length))` with the module's byte offset and length. The section supports seeking for format detection and excludes trailing data.

MOD stores no independent pattern count or sample offset, so a full pattern's worth of trailing data can shift the inferred sample boundary. The loader reserves the declared sample bank at the end and requires whole patterns covering all active orders, including any gaps. If truncation removes exactly a whole pattern's worth of sample data, the bytes can also describe a complete song with one fewer stored pattern. In that case the loader accepts the complete shorter layout.

S3M and XM support `Yxy` panbrello. S3M also supports `Pxy` slides, `S5x` waveform selection and internal MIDI filter macros (`SFx`, `Zxx` and command 28). XM restricts extended `X` commands by default outside ModPlug/OpenMPT files. `X1x` and `X2x` remain available in either mode.

For Scream Tracker 3 files written before 3.20, the loader recognizes PixPlay
panning when all `Zxx` values are in `00..0F`, both sides of `08` occur and
the off-center count is at least the channel count. Equal and left-heavy counts
qualify. Right-heavy counts qualify only when `right - left < channel count`.
Qualifying commands become `S8x`,
including center `Z08`. Command 28 always retains its macro meaning.

IT `0x1B` and XM `0x26` extend the preceding command on the same channel
within a pattern. Offsets accept one or two extra bytes and address sample
frames directly. Tempo, order jumps, pattern breaks and IT fine tuning
(`0x1E` and smooth `0x1F`) accept one extra byte. Extended XM tempos subtract
`0x20` from the high byte. Order and row indices are eight-bit; destinations
above 255 are ignored, never truncated. Continuation rows keep their notes,
volume columns and timing.

IT `S9F` starts a new PCM note at the last frame of the active loop or sample.
On a sounding note, `S9F` reverses at the current position and `S9E` resumes
forward motion there. Other voices using the same sample are unaffected.

IT `0x1D xy` delays a note until tick `x` and uses the `SCx` cut path at
tick `x + y`. A zero delay starts immediately. The cut affects an existing
note, not a new attack on the same tick, including when `y` is zero. A pattern delay
can repeat a delayed onset, but the cut is timed from the original row start
and never carries into the next row.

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
output. This preserves the dry mix for both channel sends and master inserts
in stereo and premix playback.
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

### Seeking with playback state

`Start.Order`, `Start.Row` and `TransportControl.SeekBeat` select a position quickly
without reconstructing earlier notes. For state-aware seeking, pause ticking and
use the `machine.SeekControl` implemented by `machine.NewMachine`:

```go
seek := player.(machine.SeekControl)
frames, err := seek.FramesTo(order, row, sampleRate, maxTicks)
if err != nil {
	return err
}
if err := seek.SeekTo(order, row, sampleRate, maxTicks); err != nil {
	return err
}
```

`FramesTo` is an optional query. Both calls render privately from the song start
to the first visit to the zero-based order and row, following jumps and loops.
Supply the playback sample rate and a positive tick budget. `machine.ErrSeekLimit`
means the search exhausted the budget; `machine.ErrUnreachable` means playback
ended without reaching the target or the order was outside the song. A failed
search leaves the current player in place. Cost is proportional to audio skipped.

`SeekTo` replaces the playback state inside the same machine. Discard queued
audio and start a fresh pull renderer if buffering output. The next `Tick` plays
the first target tick once. Pre-roll rebuilds voices, sample positions, effect
memory, tempo and built-in processing using stereo output. It does not recreate
host-side mixing, external notes or third-party DSP history. Queries do not open
hosted processors or send MIDI. For a committed seek the host must supply fresh
independent processors; Playback restores the last supported parameter values,
not historical MIDI, SysEx or parameters that generate MIDI messages.

## Bugs

### Known bugs and limitations

| Tags | Notes |
|------|-------|
| `it` | Hardware clock scheduling, device I/O and note cleanup belong to the host. GoTracker offers optional Windows routes. |
| `it` | **DMO Compressor:** At 48 kHz, every pre-delay setting from 0 to 4 ms produces the same two-frame delay. |
| `it` | **DMO WavesReverb:** At high sample rates such as 96 kHz, some reflections arrive earlier than their nominal delays suggest. The delay indices wrap at 4096 frames for comb filters and 1024 frames for all-pass filters. |

### Unknown bugs

* There are many, we're sure.

## Further reading

Take a look at the fmoddoc2 documentation that the folks at FireLight studios released forever ago - it has great info how how to make a mod player, upgrade it to an s3m player, and then dork around with the internals a bit.
