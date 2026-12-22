package mixing

// ChannelData is a single channel's data
type ChannelData []Data

func (channels ChannelData) UseIntegerStems() {
	for index := range channels {
		channels[index].integerStem = true
	}
}
