package ingest

// XDR puts a 4-byte word in front of an array (its element count), an optional
// value (its present flag) and a union's arm (its discriminant).
const (
	arrayCountSize   = 4
	optionalFlagSize = 4
	discriminantSize = 4
)

// xdrCursor is a position in an XDR buffer. The functions below read the value
// at the cursor with its generated view and move the cursor past it.
type xdrCursor struct {
	buf []byte
	pos int
}

// xdrView is a generated XDR view type.
type xdrView interface {
	~[]byte
	MustRaw() []byte
}

// read returns the value of type View at the cursor and moves past it.
// buf[pos:] runs to the end of buf; MustRaw trims it to exactly the value's
// bytes, by reading the value as its XDR type, and panics on malformed bytes,
// which walk returns as an error.
func read[View xdrView](cursor *xdrCursor) View {
	value := View(View(cursor.buf[cursor.pos:]).MustRaw())
	cursor.pos += len(value)
	return value
}

// skip moves the cursor past the value of type View.
func skip[View xdrView](cursor *xdrCursor) {
	read[View](cursor)
}

// arrayCount returns the element count of the array of type Array at the
// cursor and moves to its first element.
func arrayCount[Array interface {
	~[]byte
	MustCount() int
}](cursor *xdrCursor) int {
	count := Array(cursor.buf[cursor.pos:]).MustCount()
	cursor.pos += arrayCountSize
	return count
}

// optionalPresent reports whether the optional value of type Optional at the
// cursor is present, and moves past its flag to the value.
func optionalPresent[Optional interface {
	~[]byte
	MustUnwrap() (Value, bool)
}, Value any](cursor *xdrCursor) bool {
	_, present := Optional(cursor.buf[cursor.pos:]).MustUnwrap()
	cursor.pos += optionalFlagSize
	return present
}
