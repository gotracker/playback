package pcm

type baseSampleData struct {
	pos      int
	length   int
	channels int
}

func (s *baseSampleData) Channels() int { return s.channels }
func (s *baseSampleData) Length() int   { return s.length }
func (s *baseSampleData) Seek(pos int)  { s.pos = max(0, pos) }
func (s *baseSampleData) Tell() int     { return s.pos }
