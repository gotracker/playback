package mixing

type VoiceTailSource interface {
	DrainVoiceTails(*StereoMixer)
}
