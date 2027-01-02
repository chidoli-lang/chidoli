package interp

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"syscall"
)

const (
	// DefaultRecordVersion is the version in the first line of a record (18.2)
	// when no other version is requested.
	DefaultRecordVersion = "v0.7.0"
	hashDigits           = 2 * sha256.Size

	// maxName is the longest name in C (4.8, 18.4). No value but an x... word
	// (27.4) is as long.
	maxName = 255

	// recordBufSize is the fixed buffer size used to stream a record during
	// replay, so memory does not grow with line or word length (12.6, 27.4).
	recordBufSize = 16 * 1024

	// Canonical NaN bit patterns in 27.4 (lowest byte first: 0000c07f and
	// 000000000000f87f).
	canonF32NaN uint32 = 0x7fc00000
	canonF64NaN uint64 = 0x7ff8000000000000

	hexDigitsLower = "0123456789abcdef"
)

var (
	canonF32NaNBytes = [4]byte{0x00, 0x00, 0xc0, 0x7f}
	canonF64NaNBytes = [8]byte{0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0xf8, 0x7f}
	unhexLower       = func() [256]byte {
		var t [256]byte
		for i := range t {
			t[i] = 0xff
		}
		for c := byte('0'); c <= '9'; c++ {
			t[c] = c - '0'
		}
		for c := byte('a'); c <= 'f'; c++ {
			t[c] = c - 'a' + 10
		}
		return t
	}()
)

func validRecordVersion(version string) bool {
	return version == "v0.6.1" || version == "v0.7.0"
}

func recordPrefix(version string) string {
	return "chidoli-record " + version + "\nprogram "
}

func recordProgramHash(src []byte) [sha256.Size]byte {
	sum := sha256.Sum256(src)
	// 23.14: single-module program hash is SHA-256 of "<sha256-hex>\n".
	return sha256.Sum256([]byte(fmt.Sprintf("%x\n", sum)))
}

// RecordProgramHash computes the program hash for a record (18.2, 23.14) over
// all modules in 23.3 order.
func RecordProgramHash(mods []*Module) [sha256.Size]byte {
	if len(mods) == 0 {
		return recordProgramHash(nil)
	}
	var b strings.Builder
	for _, m := range mods {
		sum := sha256.Sum256(m.Src)
		fmt.Fprintf(&b, "%x", sum)
		if m.Name != "" {
			b.WriteByte(' ')
			b.WriteString(m.Name)
		}
		b.WriteByte('\n')
	}
	return sha256.Sum256([]byte(b.String()))
}

// Record is a checked record (18.2) that a run reads line by line.
type Record struct {
	file  *os.File // the copy, which has no name any more
	rs    io.ReadSeeker
	lines *bufio.Reader
	mem   []byte // when non-nil, readByte reads from mem instead of lines
	line  int    // number of the line read last
	hash  string // hash recorded in line 2
	// otherProgram: the record is from a source with another hash (18.4).
	otherProgram bool
	// nextRes is the last resource number handed out by a result Some (27.4).
	nextRes uint64
}

// SetProgramHash updates whether the record's hash matches sum (18.4, 23.14).
func (rec *Record) SetProgramHash(sum [sha256.Size]byte) {
	rec.otherProgram = rec.hash != hex.EncodeToString(sum[:])
}

// recordOpenHook, if not nil, is called with the path between the check of
// OpenRecord and the opening of the file. Only tests set it.
var recordOpenHook func(path string)

// OpenRecordVersion checks the record at path (18.4) against version and
// copies it whole in the same pass, so that the run does not depend on the file
// (18.1). Call SetProgramHash before running. Every error is one with exit code 2.
func OpenRecordVersion(path string, version string) (*Record, error) {
	if !validRecordVersion(version) {
		return nil, fmt.Errorf("invalid record version %q", version)
	}
	// 18.1: a regular file, found without opening the file.
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	if recordOpenHook != nil {
		recordOpenHook(path)
	}
	// The path may name another file by now. O_NONBLOCK keeps the opening of
	// a FIFO from waiting for a writer; a regular file reads as without it.
	in, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer in.Close()
	opened, err := in.Stat()
	if err != nil {
		return nil, err
	}
	if !opened.Mode().IsRegular() {
		return nil, errors.New("not a regular file when it was opened")
	}
	if !os.SameFile(info, opened) {
		return nil, errors.New("the path names a different file from the one checked")
	}
	tmp, err := os.CreateTemp("", "chidoli-record-")
	if err != nil {
		return nil, err
	}
	rec, err := copyRecord(tmp, in, version)
	if err != nil {
		tmp.Close()
		return nil, err
	}
	return rec, nil
}

func copyRecord(tmp *os.File, in io.Reader, version string) (*Record, error) {
	// Without its name the copy goes away with the process, however it ends.
	if err := os.Remove(tmp.Name()); err != nil {
		return nil, err
	}
	hash, err := checkRecordVersion(io.TeeReader(in, tmp), version)
	if err != nil {
		return nil, err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	rec, err := newRecord(tmp, hash, version)
	if err != nil {
		return nil, err
	}
	rec.file = tmp
	return rec, nil
}

// newRecord reads a record that checkRecordVersion accepted, from its start.
func newRecord(r io.ReadSeeker, hash string, version string) (*Record, error) {
	if _, err := io.CopyN(io.Discard, r, int64(len(recordPrefix(version))+hashDigits+1)); err != nil {
		return nil, err
	}
	return &Record{
		rs:           r,
		lines:        bufio.NewReaderSize(r, recordBufSize),
		line:         2,
		hash:         hash,
		otherProgram: true,
	}, nil
}

// Close gives the copy of the record back.
func (rec *Record) Close() error { return rec.file.Close() }

// lineState says what the parts of a line so far are.
type lineState int

const (
	lineStart  lineState = iota // nothing yet
	lineClock                   // clock
	lineCall                    // call
	lineArgs                    // call, a name and any number of values
	lineEquals                  // the same and =
	lineFull                    // a form that takes no other part
	lineBad                     // no form of 18.4
)

// checkRecordVersion reads r to its end, checks it as 18.4 says for version,
// and returns its hash. It keeps one part of one line at a time, so its memory
// does not grow with the record or with a line of it (12.6).
func checkRecordVersion(r io.Reader, version string) (hash string, err error) {
	if !validRecordVersion(version) {
		return "", fmt.Errorf("invalid record version %q", version)
	}
	prefix := recordPrefix(version)
	in := bufio.NewReaderSize(r, 1<<16)
	head := make([]byte, len(prefix)+hashDigits+1)
	if _, err := io.ReadFull(in, head); err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", err
	}
	rest, ok := strings.CutPrefix(string(head), prefix)
	hash, ended := strings.CutSuffix(rest, "\n")
	if !ok || !ended || strings.Trim(hash, "0123456789abcdef") != "" {
		return "", fmt.Errorf("it does not begin with the two first lines of a record of %s", version)
	}
	state, line := lineStart, 3
	part := make([]byte, 0, maxName+1)
	partLen := 0
	xHex, xHexOdd := false, false
	for {
		c, err := in.ReadByte()
		if err == io.EOF {
			// What follows the last LF is an incomplete line, not checked.
			return hash, nil
		}
		if err != nil {
			return "", err
		}
		if c != ' ' && c != '\n' {
			if partLen == 0 {
				xHex = c == 'x'
				xHexOdd = false
			} else if xHex {
				if isLowerHex(c) {
					xHexOdd = !xHexOdd
				} else {
					xHex = false
				}
			}
			partLen++
			// One byte more than maxName is enough to see that a name or non-x value is too long.
			if len(part) <= maxName {
				part = append(part, c)
			}
			continue
		}
		state = state.nextBytes(part, xHex && !xHexOdd)
		part = part[:0]
		partLen = 0
		xHex, xHexOdd = false, false
		if c == '\n' {
			if state != lineEquals && state != lineFull {
				return "", fmt.Errorf("line %d has no form of a line of a record", line)
			}
			state = lineStart
			line++
		}
	}
}

func (s lineState) nextBytes(part []byte, isXHex bool) lineState {
	switch s {
	case lineStart:
		switch string(part) {
		case "clock":
			return lineClock
		case "call":
			return lineCall
		}
	case lineCall:
		if isCName(part) {
			return lineArgs
		}
	case lineArgs:
		if len(part) == 1 && part[0] == '=' {
			return lineEquals
		}
		if isXHex || isRecordValue(part) {
			return lineArgs
		}
	case lineClock:
		if isXHex || isRecordValue(part) {
			return lineFull
		}
	case lineEquals:
		if isXHex || isRecordValue(part) {
			return lineEquals
		}
	case lineFull, lineBad:
	default:
		panic(fmt.Sprintf("unexpected lineState: %d", s))
	}
	return lineBad
}

func isLowerHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f'
}

// parseDecimalBounded reads a decimal number from 1 to limit, without a leading
// zero. The limit is at least 9.
func parseDecimalBounded(digits []byte, limit uint64) (uint64, bool) {
	if len(digits) == 0 || digits[0] < '1' || digits[0] > '9' {
		return 0, false
	}
	var n uint64
	for _, c := range digits {
		if c < '0' || c > '9' {
			return 0, false
		}
		d := uint64(c - '0')
		if n > (limit-d)/10 {
			return 0, false
		}
		n = n*10 + d
	}
	return n, true
}

func parseLowerHexUint(digits []byte) (uint64, bool) {
	var u uint64
	for _, c := range digits {
		d, ok := fromLowerHex(c)
		if !ok {
			return 0, false
		}
		u = u<<4 | uint64(d)
	}
	return u, true
}

func isResourceNumber(digits []byte) bool {
	_, ok := parseDecimalBounded(digits, math.MaxInt64)
	return ok
}

func isCName(s []byte) bool {
	if len(s) == 0 || len(s) > maxName || isDigit(s[0]) {
		return false
	}
	for _, c := range s {
		if !isAlpha(c) && !isDigit(c) && c != '_' {
			return false
		}
	}
	return true
}

// isRecordValue reports whether the table of 18.2 or 27.4 writes text for some
// type. Long x... byte values are checked while streaming.
// The smaller integer types write nothing that i64 and u64 do not.
func isRecordValue(text []byte) bool {
	switch string(text) {
	case "none", "true", "false", "nan":
		return true
	}
	if len(text) == 0 {
		return false
	}
	if text[0] == '#' {
		return isResourceNumber(text[1:])
	}
	if len(text) >= 2 && text[0] == '0' && text[1] == 'x' {
		switch len(text) {
		case 10:
			u, ok := parseLowerHexUint(text[2:])
			return ok && uint32(u)&0x7fffffff <= 0x7f800000
		case 18:
			u, ok := parseLowerHexUint(text[2:])
			return ok && u&0x7fffffffffffffff <= 0x7ff0000000000000
		default:
			return false
		}
	}
	if len(text) == 1 && text[0] == '0' {
		return true
	}
	neg := text[0] == '-'
	digits := text
	limit := uint64(math.MaxUint64)
	if neg {
		digits = text[1:]
		limit = 1 << 63
	}
	_, ok := parseDecimalBounded(digits, limit)
	return ok
}

// appendRecorded appends a value formatted as the table of 18.2 says.
func appendRecorded(dst []byte, typ *Type, v Value) []byte {
	switch typ.Kind {
	case TyI8, TyI16, TyI32, TyI64:
		return strconv.AppendInt(dst, int64(v.u), 10)
	case TyU8, TyU16, TyU32, TyU64:
		return strconv.AppendUint(dst, v.u, 10)
	case TyBool:
		return strconv.AppendBool(dst, v.u != 0)
	case TyF32:
		bits := uint32(v.u)
		if bits&0x7fffffff > 0x7f800000 {
			return append(dst, "nan"...)
		}
		dst = append(dst, '0', 'x')
		for shift := 28; shift >= 0; shift -= 4 {
			dst = append(dst, hexDigitsLower[(bits>>shift)&0xf])
		}
		return dst
	case TyF64:
		if v.u&0x7fffffffffffffff > 0x7ff0000000000000 {
			return append(dst, "nan"...)
		}
		dst = append(dst, '0', 'x')
		for shift := 60; shift >= 0; shift -= 4 {
			dst = append(dst, hexDigitsLower[(v.u>>shift)&0xf])
		}
		return dst
	default:
		panic(fmt.Sprintf("unexpected type kind in a record: %d", typ.Kind))
	}
}

// formatRecorded writes a value as the table of 18.2 says.
func formatRecorded(typ *Type, v Value) string {
	var buf [32]byte
	return string(appendRecorded(buf[:0], typ, v))
}

// parseRecordedBytes parses a recorded value word directly without allocating,
// enforcing the exact canonical form and range of 18.2 and 18.4.
func parseRecordedBytes(typ *Type, text []byte) (Value, bool) {
	switch typ.Kind {
	case TyI8, TyI16, TyI32, TyI64:
		if len(text) == 0 {
			return Value{}, false
		}
		if len(text) == 1 && text[0] == '0' {
			return Value{}, true
		}
		neg := text[0] == '-'
		digits := text
		w := typ.BitWidth()
		limit := (uint64(1) << (w - 1)) - 1
		if neg {
			digits = text[1:]
			limit = uint64(1) << (w - 1)
		}
		mag, ok := parseDecimalBounded(digits, limit)
		if !ok {
			return Value{}, false
		}
		if neg {
			return Value{u: -mag}, true
		}
		return Value{u: mag}, true
	case TyU8, TyU16, TyU32, TyU64:
		if len(text) == 0 {
			return Value{}, false
		}
		if len(text) == 1 && text[0] == '0' {
			return Value{}, true
		}
		limit := uint64(math.MaxUint64) >> (64 - typ.BitWidth())
		mag, ok := parseDecimalBounded(text, limit)
		if !ok {
			return Value{}, false
		}
		return Value{u: mag}, true
	case TyBool:
		if string(text) == "true" {
			return boolVal(true), true
		}
		if string(text) == "false" {
			return boolVal(false), true
		}
		return Value{}, false
	case TyF32, TyF64:
		if string(text) == "nan" {
			if typ.Kind == TyF32 {
				return Value{u: uint64(math.Float32bits(float32(math.NaN())))}, true
			}
			return Value{u: math.Float64bits(math.NaN())}, true
		}
		wantLen := 2 + int(2*typ.Size)
		if len(text) != wantLen || text[0] != '0' || text[1] != 'x' {
			return Value{}, false
		}
		bits, ok := parseLowerHexUint(text[2:])
		if !ok {
			return Value{}, false
		}
		if typ.Kind == TyF32 {
			if uint32(bits)&0x7fffffff > 0x7f800000 {
				return Value{}, false
			}
		} else if bits&0x7fffffffffffffff > 0x7ff0000000000000 {
			return Value{}, false
		}
		return Value{u: bits}, true
	default:
		panic(fmt.Sprintf("unexpected type kind in a record: %d", typ.Kind))
	}
}

// parseRecorded reads a value of type typ (18.2, 18.4).
func parseRecorded(typ *Type, text string) (Value, bool) {
	return parseRecordedBytes(typ, []byte(text))
}

func fromLowerHex(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	default:
		return 0, false
	}
}

func (rec *Record) offset() int64 {
	cur, err := rec.rs.Seek(0, io.SeekCurrent)
	if err != nil {
		panic(&StopError{IsReadErr: true})
	}
	return cur - int64(rec.lines.Buffered())
}

func (rec *Record) seekTo(off int64) {
	if _, err := rec.rs.Seek(off, io.SeekStart); err != nil {
		panic(&StopError{IsReadErr: true})
	}
	rec.lines.Reset(rec.rs)
}

func (rec *Record) readByte() (byte, bool) {
	if rec.mem != nil {
		if len(rec.mem) == 0 {
			return 0, false
		}
		c := rec.mem[0]
		rec.mem = rec.mem[1:]
		return c, true
	}
	c, err := rec.lines.ReadByte()
	if err == nil {
		return c, true
	}
	if err == io.EOF {
		return 0, false
	}
	panic(&StopError{IsReadErr: true})
}

func (rec *Record) matchByte(want byte) bool {
	c, ok := rec.readByte()
	return ok && c == want
}

func (rec *Record) matchLiteral(s string) bool {
	for i := 0; i < len(s); i++ {
		if !rec.matchByte(s[i]) {
			return false
		}
	}
	return true
}

func (rec *Record) matchBytes(b []byte) bool {
	for _, want := range b {
		if !rec.matchByte(want) {
			return false
		}
	}
	return true
}

func (rec *Record) readSmallWord(buf []byte) ([]byte, byte, bool) {
	n := 0
	for {
		c, ok := rec.readByte()
		if !ok {
			return nil, 0, false
		}
		if c == ' ' || c == '\n' {
			return buf[:n], c, n > 0
		}
		if n >= len(buf) {
			return nil, 0, false
		}
		buf[n] = c
		n++
	}
}

func (rec *Record) matchHexByte(b byte) bool {
	hi, ok := rec.readByte()
	if !ok || hi != hexDigitsLower[b>>4] {
		return false
	}
	lo, ok := rec.readByte()
	return ok && lo == hexDigitsLower[b&0x0f]
}

// matchHexBytes compares the digits of b with what the reader holds already,
// piece by piece, and two digits that no piece holds together one by one.
func (rec *Record) matchHexBytes(b []byte) bool {
	for len(b) > 0 {
		pairs := min(rec.lines.Buffered()/2, len(b))
		if pairs == 0 {
			if !rec.matchHexByte(b[0]) {
				return false
			}
			b = b[1:]
			continue
		}
		chunk, err := rec.lines.Peek(2 * pairs)
		if err != nil {
			panic(&StopError{IsReadErr: true})
		}
		for i, x := range b[:pairs] {
			if chunk[2*i] != hexDigitsLower[x>>4] || chunk[2*i+1] != hexDigitsLower[x&0x0f] {
				return false
			}
		}
		if _, err := rec.lines.Discard(2 * pairs); err != nil {
			panic(&StopError{IsReadErr: true})
		}
		b = b[pairs:]
	}
	return true
}

func (rec *Record) readHexByte() (byte, bool) {
	hi, ok := rec.readByte()
	if !ok {
		return 0, false
	}
	h, ok := fromLowerHex(hi)
	if !ok {
		return 0, false
	}
	lo, ok := rec.readByte()
	if !ok {
		return 0, false
	}
	l, ok := fromLowerHex(lo)
	if !ok {
		return 0, false
	}
	return h<<4 | l, true
}

// decodeHexChunk reads the pairs of hex digits in src, into dst if write is
// true; dst may be nil otherwise. It returns how many digits it took. On a
// wrong digit that includes the wrong one, as in readHexByte.
func decodeHexChunk(dst []byte, src []byte, write bool) (int, bool) {
	n := len(src) / 2
	if n == 0 {
		return 0, true
	}
	_ = src[2*n-1]
	if write {
		_ = dst[n-1]
		for j := 0; j < n; j++ {
			hi := unhexLower[src[2*j]]
			lo := unhexLower[src[2*j+1]]
			if (hi|lo)&0xf0 != 0 {
				if hi == 0xff {
					return 2*j + 1, false
				}
				return 2*j + 2, false
			}
			dst[j] = hi<<4 | lo
		}
		return 2 * n, true
	}
	for j := 0; j < n; j++ {
		hi := unhexLower[src[2*j]]
		lo := unhexLower[src[2*j+1]]
		if (hi|lo)&0xf0 != 0 {
			if hi == 0xff {
				return 2*j + 1, false
			}
			return 2*j + 2, false
		}
	}
	return 2 * n, true
}

// readHexBytes does what n calls of readHexByte do, and stops at the same
// place: a digit alone at the end of the line is taken too.
func (rec *Record) readHexBytes(dst []byte, n int64, write bool) bool {
	if rec.mem != nil {
		pairs := int64(len(rec.mem) / 2)
		if pairs > n {
			pairs = n
		}
		var out []byte
		if write {
			out = dst[:pairs]
		}
		consumed, ok := decodeHexChunk(out, rec.mem[:2*pairs], write)
		rec.mem = rec.mem[consumed:]
		if !ok {
			return false
		}
		if pairs < n {
			if len(rec.mem) > 0 {
				rec.mem = rec.mem[1:]
			}
			return false
		}
		return true
	}
	for i := int64(0); i < n; {
		avail := rec.lines.Buffered()
		if avail < 2 {
			b, ok := rec.readHexByte()
			if !ok {
				return false
			}
			if write {
				dst[i] = b
			}
			i++
			continue
		}
		pairs := int64(avail / 2)
		if pairs > n-i {
			pairs = n - i
		}
		chunk, err := rec.lines.Peek(int(2 * pairs))
		if err != nil {
			panic(&StopError{IsReadErr: true})
		}
		var out []byte
		if write {
			out = dst[i : i+pairs]
		}
		consumed, ok := decodeHexChunk(out, chunk, write)
		if _, err := rec.lines.Discard(consumed); err != nil {
			panic(&StopError{IsReadErr: true})
		}
		if !ok {
			return false
		}
		i += pairs
	}
	return true
}

// unwrapSingle skips levels that hold a single part at offset 0. The answer
// is stored in the type, so it takes no longer for a deep chain.
func unwrapSingle(typ *Type) *Type {
	if typ.singleInner != nil {
		return typ.singleInner
	}
	return typ
}

func (rec *Record) matchSlotHex(typ *Type, slot localSlot) bool {
	if !rec.matchByte('x') {
		return false
	}
	switch typ.Kind {
	case TyStr:
		sv := slot.ref.(*strView)
		checkArena(sv.mem)
		if sv.length == 0 {
			return true
		}
		return rec.matchHexBytes(sv.mem.buf[sv.off : sv.off+sv.length])
	case TySlice:
		sv := slot.ref.(*sliceView)
		checkArena(sv.mem)
		elem := unwrapSingle(sv.elemType)
		if sv.length == 0 {
			return true
		}
		if elem.Kind == TyU8 || elem.Kind == TyI8 {
			return rec.matchHexBytes(sv.mem.buf[sv.off : sv.off+sv.length])
		}
		stride := elem.Size
		for i := int64(0); i < sv.length; i++ {
			if !rec.matchValueHex(elem, sv.mem.buf, sv.off+i*stride) {
				return false
			}
		}
		return true
	default:
		checkArena(slot.mem)
		return rec.matchValueHex(typ, slot.mem.buf, slot.off)
	}
}

func (rec *Record) matchValueHex(typ *Type, buf []byte, off int64) bool {
	typ = unwrapSingle(typ)
	switch typ.Kind {
	case TyI8, TyU8, TyI16, TyU16, TyI32, TyU32, TyI64, TyU64:
		return rec.matchHexBytes(buf[off : off+typ.Size])
	case TyBool:
		b := buf[off]
		if b != 0 {
			b = 1
		}
		return rec.matchHexByte(b)
	case TyF32:
		bits := binary.LittleEndian.Uint32(buf[off : off+4])
		if bits&0x7fffffff > 0x7f800000 {
			return rec.matchHexBytes(canonF32NaNBytes[:])
		}
		return rec.matchHexBytes(buf[off : off+4])
	case TyF64:
		bits := binary.LittleEndian.Uint64(buf[off : off+8])
		if bits&0x7fffffffffffffff > 0x7ff0000000000000 {
			return rec.matchHexBytes(canonF64NaNBytes[:])
		}
		return rec.matchHexBytes(buf[off : off+8])
	case TyStruct:
		for _, f := range typ.Fields {
			if !rec.matchValueHex(f.Type, buf, off+f.Offset) {
				return false
			}
		}
		return true
	case TyArray:
		stride := typ.Elem.Size
		for i := int64(0); i < typ.Len; i++ {
			if !rec.matchValueHex(typ.Elem, buf, off+i*stride) {
				return false
			}
		}
		return true
	default:
		panic(fmt.Sprintf("unexpected type kind in record argument: %d", typ.Kind))
	}
}

func (rec *Record) readSlotHex(typ *Type, slot localSlot, write bool) bool {
	if !rec.matchByte('x') {
		return false
	}
	if typ.Kind == TySlice {
		sv := slot.ref.(*sliceView)
		var buf []byte
		if write {
			checkArena(sv.mem)
			if sv.length > 0 {
				buf = sv.mem.buf
			}
		}
		elem := unwrapSingle(sv.elemType)
		if elem.Kind == TyU8 || elem.Kind == TyI8 {
			if sv.length == 0 {
				return true
			}
			var dst []byte
			if write {
				dst = buf[sv.off : sv.off+sv.length]
			}
			return rec.readHexBytes(dst, sv.length, write)
		}
		stride := elem.Size
		for i := int64(0); i < sv.length; i++ {
			if !rec.readValueHex(elem, buf, sv.off+i*stride, write) {
				return false
			}
		}
		return true
	}
	var buf []byte
	if write {
		checkArena(slot.mem)
		buf = slot.mem.buf
	}
	return rec.readValueHex(typ, buf, slot.off, write)
}

func (rec *Record) readValueHex(typ *Type, buf []byte, off int64, write bool) bool {
	typ = unwrapSingle(typ)
	switch typ.Kind {
	case TyI8, TyU8, TyI16, TyU16, TyI32, TyU32, TyI64, TyU64, TyF32, TyF64:
		var raw [8]byte
		for i := int64(0); i < typ.Size; i++ {
			b, ok := rec.readHexByte()
			if !ok {
				return false
			}
			raw[i] = b
		}
		if !write {
			switch typ.Kind {
			case TyF32:
				bits := binary.LittleEndian.Uint32(raw[:4])
				return bits&0x7fffffff <= 0x7f800000 || bits == canonF32NaN
			case TyF64:
				bits := binary.LittleEndian.Uint64(raw[:8])
				return bits&0x7fffffffffffffff <= 0x7ff0000000000000 || bits == canonF64NaN
			}
			return true
		}
		copy(buf[off:off+typ.Size], raw[:typ.Size])
		return true
	case TyStruct:
		for _, f := range typ.Fields {
			if !rec.readValueHex(f.Type, buf, off+f.Offset, write) {
				return false
			}
		}
		return true
	case TyArray:
		stride := typ.Elem.Size
		for i := int64(0); i < typ.Len; i++ {
			if !rec.readValueHex(typ.Elem, buf, off+i*stride, write) {
				return false
			}
		}
		return true
	default:
		panic(fmt.Sprintf("unexpected type kind in record written value: %d", typ.Kind))
	}
}

func (rec *Record) badCall(pos Pos, cname string) {
	rec.stop("R0601", pos, fmt.Sprintf("line %d of the record does not fit this call: call %s", rec.line, cname))
	panic("unreachable")
}

// clockNs replays a call of clock_ns() at pos.
func (rec *Record) clockNs(pos Pos) Value {
	rec.line++
	if _, err := rec.lines.Peek(1); err == io.EOF {
		rec.stop("R0601", pos, "the record has no line left for this call: clock")
	} else if err != nil {
		panic(&StopError{IsReadErr: true})
	}
	var buf [32]byte
	if rec.matchLiteral("clock ") {
		if word, delim, ok := rec.readSmallWord(buf[:]); ok && delim == '\n' {
			if v, ok := parseRecordedBytes(TypeI64, word); ok {
				return v
			}
		}
	}
	rec.stop("R0601", pos, fmt.Sprintf("line %d of the record does not fit this call: clock", rec.line))
	panic("unreachable")
}

func appendResourceWord(dst []byte, num uint64) []byte {
	if num == 0 {
		internalf("invalid resource number 0")
	}
	return strconv.AppendUint(append(dst, '#'), num, 10)
}

func slotResourceNum(slot localSlot) uint64 {
	checkArena(slot.mem)
	return binary.LittleEndian.Uint64(slot.mem.buf[slot.off : slot.off+8])
}

func (rec *Record) readMutWords(x *ExternDecl, slots []localSlot, write bool) bool {
	firstMut := true
	si := 0
	for i, p := range x.Params {
		if paramArgMode(p.Mode) == argValue {
			continue
		}
		if p.Mode == ModeMut && x.ParamTypes[i].Kind != TyResource {
			if !firstMut && !rec.matchByte(' ') {
				return false
			}
			firstMut = false
			if !rec.readSlotHex(x.ParamTypes[i], slots[si], write) {
				return false
			}
		}
		si++
	}
	return rec.matchByte('\n')
}

// call replays a call at pos of the external function x (18.4, 27.4).
// vals holds the arguments for parameters without a mode; slots holds the
// arguments for parameters with ref or mut, each in parameter order.
func (rec *Record) call(pos Pos, x *ExternDecl, vals []Value, slots []localSlot) Value {
	rec.line++
	if _, err := rec.lines.Peek(1); err == io.EOF {
		rec.stop("R0601", pos, "the record has no line left for this call: call "+x.CName)
	} else if err != nil {
		panic(&StopError{IsReadErr: true})
	}
	if !rec.matchLiteral("call ") || !rec.matchLiteral(x.CName) {
		rec.badCall(pos, x.CName)
	}
	vi, si := 0, 0
	hasMut := false
	var argBuf [32]byte
	for i, p := range x.Params {
		if !rec.matchByte(' ') {
			rec.badCall(pos, x.CName)
		}
		pt := x.ParamTypes[i]
		if p.Mode == ModeNone {
			if !rec.matchBytes(appendRecorded(argBuf[:0], pt, vals[vi])) {
				rec.badCall(pos, x.CName)
			}
			vi++
		} else if p.Mode == ModeMove {
			if !rec.matchBytes(appendResourceWord(argBuf[:0], vals[vi].u)) {
				rec.badCall(pos, x.CName)
			}
			vi++
		} else if pt.Kind == TyResource {
			if !rec.matchBytes(appendResourceWord(argBuf[:0], slotResourceNum(slots[si]))) {
				rec.badCall(pos, x.CName)
			}
			si++
		} else {
			if !rec.matchSlotHex(pt, slots[si]) {
				rec.badCall(pos, x.CName)
			}
			if p.Mode == ModeMut {
				hasMut = true
			}
			si++
		}
	}
	if !rec.matchLiteral(" =") {
		rec.badCall(pos, x.CName)
	}
	var res Value
	nextRes := rec.nextRes
	if x.ReturnType != nil {
		if !rec.matchByte(' ') {
			rec.badCall(pos, x.CName)
		}
		var buf [32]byte
		word, delim, ok := rec.readSmallWord(buf[:])
		wantDelim := byte('\n')
		if hasMut {
			wantDelim = ' '
		}
		if !ok || delim != wantDelim {
			rec.badCall(pos, x.CName)
		}
		if x.ReturnType.Kind == TyOption && x.ReturnType.Elem.Kind == TyResource {
			if string(word) == "none" {
				res = makeCase(x.ReturnType, 0, Value{})
			} else if next := nextRes + 1; next <= math.MaxInt64 && bytes.Equal(word, appendResourceWord(argBuf[:0], next)) {
				nextRes = next
				res = makeCase(x.ReturnType, 1, Value{u: next})
			} else {
				rec.badCall(pos, x.CName)
			}
		} else {
			res, ok = parseRecordedBytes(x.ReturnType, word)
			if !ok {
				rec.badCall(pos, x.CName)
			}
		}
		if !hasMut {
			rec.nextRes = nextRes
			return res
		}
	} else if !hasMut {
		if !rec.matchByte('\n') {
			rec.badCall(pos, x.CName)
		}
		return Value{}
	} else {
		if !rec.matchByte(' ') {
			rec.badCall(pos, x.CName)
		}
	}
	// If the rest of the line is already in the buffer, validate and write
	// directly from it without seeking back and re-reading the file.
	if n := rec.lines.Buffered(); n > 0 {
		if peek, err := rec.lines.Peek(n); err == nil {
			if lf := bytes.IndexByte(peek, '\n'); lf >= 0 {
				line := peek[:lf+1]
				rec.mem = line
				ok := rec.readMutWords(x, slots, false)
				rec.mem = nil
				if !ok {
					rec.badCall(pos, x.CName)
				}
				rec.mem = line
				ok = rec.readMutWords(x, slots, true)
				rec.mem = nil
				if !ok {
					panic(&StopError{IsReadErr: true})
				}
				if _, err := rec.lines.Discard(lf + 1); err != nil {
					panic(&StopError{IsReadErr: true})
				}
				rec.nextRes = nextRes
				return res
			}
		}
	}
	// Validate all written mut words and the terminating LF first, then seek
	// back and write them into place (27.4).
	writtenOff := rec.offset()
	for _, write := range [2]bool{false, true} {
		if write {
			rec.seekTo(writtenOff)
		}
		if !rec.readMutWords(x, slots, write) {
			if write {
				panic(&StopError{IsReadErr: true})
			}
			rec.badCall(pos, x.CName)
		}
	}
	rec.nextRes = nextRes
	return res
}

// finish checks that nothing is left when main returns from its first call.
func (rec *Record) finish(mainPos Pos) {
	switch _, err := rec.lines.Peek(1); err {
	case nil:
		rec.stop("R0602", mainPos, fmt.Sprintf("the record goes on with line %d after the end of the program", rec.line+1))
	case io.EOF:
	default:
		panic(&StopError{IsReadErr: true})
	}
}

func (rec *Record) stop(code string, pos Pos, msg string) {
	if rec.otherProgram {
		msg += " (this program is not the one that was recorded)"
	}
	stopf(code, pos, msg)
}
