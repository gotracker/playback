package render

// RowRender is the final output of a single row's data
type RowRender struct {
	Order   int
	Row     int
	Tick    int
	RowText RowStringer
}
