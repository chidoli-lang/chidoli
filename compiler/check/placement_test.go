package check

import "testing"

func TestResourcePlacement(t *testing.T) {
	const base = "resource File\n\nfn main() {}\n\n"
	const getFile = "fn make_file() -> File {\n    return make_file()\n}\n\n"
	const openFile = "extern \"open_file\" fn open_file() -> Option[File]\n\n"
	const inspect = "fn inspect[T](x: T) {}\n\n"
	block := func(body string) string { return "fn work() {\n    " + body + "\n}\n" }
	for _, test := range []struct {
		name, source, code, message string
	}{
		{"26.1 plain parameter bare", "fn work(file: @File) {}", "E4020", "type is not allowed here"},
		{"26.1 plain parameter tagged", "fn work(file: @Option[File]) {}", "E4020", "type is not allowed here"},
		{"26.1 generic borrowed parameter", "fn work[T](x: T, file: mut @File) {}", "E4020", "type is not allowed here"},
		{"26.1 generic move parameter", "fn work[T](x: T, file: move @Option[File]) {}", "E4020", "type is not allowed here"},
		{"26.1 result bare", getFile, "", ""},
		{"26.1 local tagged", openFile + "fn work() -> Option[File] {\n    let file: Option[File] = open_file()\n    return move file\n}", "", ""},
		{"26.1 borrowed parameter bare", "fn work(file: ref File) {}", "", ""},
		{"26.1 borrowed parameter tagged", "fn work(file: mut @Option[File]) {}", "E4020", "type is not allowed here"},
		{"26.1 move parameter bare", "fn work(file: move File) -> File {\n    return move file\n}", "", ""},
		{"26.1 move parameter tagged", "fn work(file: move Option[File]) -> Option[File] {\n    return move file\n}", "", ""},
		{"26.1 move parameter ordinary", "fn work(n: move @i64) {}", "E4020", "type is not allowed here"},
		{"5.14 type payload bare", "fn work() -> Option[File] {\n    return None\n}", "", ""},
		{"5.14 type payload tagged", "fn work() -> Option[@Option[File]] {\n    return None\n}", "E4020", "type is not allowed here"},
		{"26.2 move operand bare", getFile + "fn work() -> File {\n    let file = make_file()\n    return move file\n}", "", ""},
		{"26.2 move operand tagged", openFile + "fn work() -> Option[File] {\n    let file = open_file()\n    return move file\n}", "", ""},
		{"26.2 move operand ordinary", block("let n = 1\n    let other = move @n"), "E4034", "move requires a resource"},
		{"26.3 uninitialized bare", block("var @file: File"), "E4022", "resource requires an initializer"},
		{"26.3 uninitialized tagged", block("var @file: Option[File]"), "E4022", "resource requires an initializer"},
		{"7.3 assignment bare", getFile + block("var file = make_file()\n    @file = make_file()"), "E5003", "assignment to an immutable place"},
		{"7.3 assignment tagged", openFile + block("var file = open_file()\n    @file = open_file()"), "E5003", "assignment to an immutable place"},
		{"6.16 array element bare", getFile + block("let xs = @[make_file()]"), "E4020", "array elements must have a value type"},
		{"6.16 array element tagged", openFile + block("let xs = @[open_file()]"), "E4020", "array elements must have a value type"},
		{"5.14 Some payload bare", getFile + "fn work() -> Option[File] {\n    let file = Some(make_file())\n    return move file\n}", "", ""},
		{"5.14 Some payload tagged", openFile + block("let x = @Some(open_file())"), "E4020", "payload must have a value type"},
		{"5.14 ok_or error bare", getFile + block("let x = @ok_or(Some(1), make_file())"), "E4020", "payload must have a value type"},
		{"5.14 ok_or error tagged", openFile + block("let x = @ok_or(Some(1), open_file())"), "E4020", "payload must have a value type"},
		{"13.3 zeroed bare", block("let x: File = @zeroed()"), "E4001", "expected File, found zeroed() requiring a value type"},
		{"13.3 zeroed tagged", block("let x: Option[File] = @zeroed()"), "E4001", "expected Option[File], found zeroed() requiring a value type"},
		{"10.2 select expected bare", getFile + block("let x: File = @select(true, make_file(), make_file())"), "E4001", "expected File, found select requiring a value type"},
		{"10.2 select expected tagged", openFile + block("let x: Option[File] = @select(true, open_file(), open_file())"), "E4001", "expected Option[File], found select requiring a value type"},
		{"10.2 select inferred bare", getFile + block("let x = select(true, @make_file(), make_file())"), "E4001", "expected a value type for select, found File"},
		{"10.2 select inferred tagged", openFile + block("let x = select(true, @open_file(), open_file())"), "E4001", "expected a value type for select, found Option[File]"},
		{"24.4 inferred argument bare", getFile + inspect + block("inspect(@make_file())"), "E4020", "type argument must be a value type"},
		{"24.4 inferred argument tagged", openFile + inspect + block("inspect(@open_file())"), "E4020", "type argument must be a value type"},
	} {
		t.Run(test.name, func(t *testing.T) {
			source := base + test.source + "\n"
			if test.code == "" {
				if d := Check(parse(t, source)); d != nil {
					t.Fatal(d.Format("test.chi"))
				}
				return
			}
			source, at := marked(t, source)
			if d := Check(parse(t, source)); d == nil || d.Code != test.code || d.Message != test.message || d.Position != at || d.Help != "" {
				t.Fatalf("got %+v, want %s at %v with message %q and no help", d, test.code, at, test.message)
			}
		})
	}
}

// 5.14 and 26.1. Only named payload syntax reaches resourcePayloadType.
// Applied syntax for a nested Option is rejected through ordinaryType.
func TestResourcePayloadRejectsTaggedType(t *testing.T) {
	tagged := &checkedType{kind: optionKind, elem: &checkedType{kind: resourceKind}}
	if resourcePayloadType.allowsResource(tagged) {
		t.Fatal("a tagged resource cannot stand as the payload type")
	}
}
