// Package builtin describes the built-in types and functions recognized by the compiler.
package builtin

import (
	"iter"
	"maps"
	"regexp"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

var SnakeName = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)

// Importable checks whether an import can bind a spelling in an empty scope.
func Importable(name string) bool {
	return !Predeclared(name) && !lexer.IsWord(name) && SnakeName.MatchString(name)
}

type Operation uint8

const (
	Unknown Operation = iota
	Tagged
	OptionOr
	Checked
	Saturating
	Wrapping
	Negate
	Shift
	Print
	Assert
	Select
	Copy
	Zeroed
	Filled
	Clock
	AllocateZeroed
	AllocateFilled
	AllocateList
	AllocatePool
	AllocateMap
	AllocateSaves
	Save
	Restore
	PoolElement
	Get
	PoolSet
	Remove
	PoolIndex
	MapPut
	Append
	Clear
	CopyString
	IsUTF8
	Dot
	Cross
	Sqrt
	LaneLoad
	LaneStore
	MaskReduce
	AppendBytes
	ReadBytes
	Attempt
)

type Param uint8

const (
	Value Param = iota
	MutArena
	MutList
	MutPool
	RefPool
	RefPoolOrMap
	MutPoolOrMap
	MutListOrMap
	MutMap
	MutSaves
	MutWithPools
	RefExpected
	RefUTF8
	RefLaneSlice
	MutLaneSlice
	RefBytes
	MutIndex
)

type Allocation uint8

const (
	NoAllocation Allocation = iota + 1
	TakesMemory
)

type Function struct {
	Allocation    Allocation
	Operator      string // Arithmetic operator or runtime helper suffix.
	Op            Operation
	Arity         uint8
	Params        [3]Param
	Constant      bool
	NoResult      bool
	ValueContext  bool // Preserve the expected type when defaulting a value.
	BorrowString  bool // Borrow string arguments and pass other arguments by value.
	ReuseArgSlot  bool // The argument's temporary also holds the result.
	PreservesRows bool
	Option        bool // Tagged constructor returns an Option.
	Tag           uint8
	LaneWidth     int64 // Number of lanes loaded or stored.
}

const (
	NoneCase = "None"
	SomeCase = "Some"
	OkCase   = "Ok"
	ErrCase  = "Err"
)

// CaseNames lists the predeclared cases in tag order.
func CaseNames(option bool) [2]string {
	if option {
		return [2]string{NoneCase, SomeCase}
	}
	return [2]string{OkCase, ErrCase}
}

// ForwardsResource reports whether the result can carry the resource
// from the first argument (26.2 and 26.4).
func (f Function) ForwardsResource() bool {
	// None is a zero-argument tagged constructor with no payload.
	return f.Op == OptionOr || f.Op == Tagged && f.Arity != 0 && (f.Option || f.Tag == 0)
}

// NeedsResultType reports whether the call requires a type from its context.
func (f Function) NeedsResultType() bool {
	switch f.Op {
	case Tagged:
		return !f.Option || f.Arity == 0
	case Zeroed, Filled, AllocateZeroed, AllocateList, AllocatePool, AllocateMap, AllocateSaves, ReadBytes:
		return true
	}
	return false
}

var functions = map[string]Function{
	"attempt":        {Allocation: TakesMemory, Op: Attempt, Arity: 2, Params: [3]Param{MutArena}},
	SomeCase:         {Allocation: NoAllocation, Op: Tagged, Arity: 1, Constant: true, Option: true, Tag: 1},
	OkCase:           {Allocation: NoAllocation, Op: Tagged, Arity: 1, Constant: true},
	ErrCase:          {Allocation: NoAllocation, Op: Tagged, Arity: 1, Constant: true, Tag: 1},
	"ok_or":          {Allocation: NoAllocation, Op: OptionOr, Arity: 2},
	"checked_add":    {Allocation: NoAllocation, Op: Checked, Arity: 2, Operator: "add"},
	"checked_sub":    {Allocation: NoAllocation, Op: Checked, Arity: 2, Operator: "sub"},
	"checked_mul":    {Allocation: NoAllocation, Op: Checked, Arity: 2, Operator: "mul"},
	"checked_div":    {Allocation: NoAllocation, Op: Checked, Arity: 2, Operator: "div"},
	"checked_rem":    {Allocation: NoAllocation, Op: Checked, Arity: 2, Operator: "rem"},
	"saturating_add": {Allocation: NoAllocation, Op: Saturating, Arity: 2, Operator: "add"},
	"saturating_sub": {Allocation: NoAllocation, Op: Saturating, Arity: 2, Operator: "sub"},
	"saturating_mul": {Allocation: NoAllocation, Op: Saturating, Arity: 2, Operator: "mul"},
	"print":          {Allocation: NoAllocation, Op: Print, Arity: 1, NoResult: true, BorrowString: true},
	"assert":         {Allocation: NoAllocation, Op: Assert, Arity: 1, NoResult: true},
	"select":         {Allocation: NoAllocation, Op: Select, Arity: 3},
	"copy":           {Allocation: NoAllocation, Op: Copy, Arity: 1, Constant: true, ReuseArgSlot: true},
	"zeroed":         {Allocation: NoAllocation, Op: Zeroed, Constant: true, ValueContext: true},
	"filled":         {Allocation: NoAllocation, Op: Filled, Arity: 1, Constant: true, ValueContext: true},
	"clock_ns":       {Allocation: NoAllocation, Op: Clock},
	"wrapping_add":   {Allocation: NoAllocation, Op: Wrapping, Arity: 2, Operator: "+"},
	"wrapping_sub":   {Allocation: NoAllocation, Op: Wrapping, Arity: 2, Operator: "-"},
	"wrapping_mul":   {Allocation: NoAllocation, Op: Wrapping, Arity: 2, Operator: "*"},
	"wrapping_neg":   {Allocation: NoAllocation, Op: Negate, Arity: 1},
	"wrapping_shl":   {Allocation: NoAllocation, Op: Shift, Arity: 2},
	"alloc_zeroed":   {Allocation: TakesMemory, Op: AllocateZeroed, Arity: 2, Params: [3]Param{MutArena}},
	"alloc_filled":   {Allocation: TakesMemory, Op: AllocateFilled, Arity: 3, Params: [3]Param{MutArena}},
	"alloc_list":     {Allocation: TakesMemory, Op: AllocateList, Arity: 2, Params: [3]Param{MutArena}},
	"alloc_pool":     {Allocation: TakesMemory, Op: AllocatePool, Arity: 2, Params: [3]Param{MutArena}},
	"alloc_map":      {Allocation: TakesMemory, Op: AllocateMap, Arity: 2, Params: [3]Param{MutArena}},
	"alloc_saves":    {Allocation: TakesMemory, Op: AllocateSaves, Arity: 3, Params: [3]Param{MutArena, RefExpected}},
	"save":           {Allocation: NoAllocation, Op: Save, Arity: 3, NoResult: true, Params: [3]Param{MutSaves, Value, RefExpected}},
	"restore":        {Allocation: NoAllocation, Op: Restore, Arity: 3, NoResult: true, Params: [3]Param{MutWithPools, RefExpected}},
	"insert":         {Allocation: NoAllocation, Op: PoolElement, Arity: 2, Params: [3]Param{MutPool}},
	"get":            {Allocation: NoAllocation, Op: Get, Arity: 2, Params: [3]Param{RefPoolOrMap}},
	"set":            {Allocation: NoAllocation, Op: PoolSet, Arity: 3, PreservesRows: true, Params: [3]Param{MutPool}},
	"remove":         {Allocation: NoAllocation, Op: Remove, Arity: 2, Params: [3]Param{MutPoolOrMap}},
	"put":            {Allocation: NoAllocation, Op: MapPut, Arity: 3, Params: [3]Param{MutMap}},
	"handle_at":      {Allocation: NoAllocation, Op: PoolIndex, Arity: 2, Params: [3]Param{RefPool}},
	"append":         {Allocation: NoAllocation, Op: Append, Arity: 2, NoResult: true, Params: [3]Param{MutList}},
	"append_bytes":   {Allocation: NoAllocation, Op: AppendBytes, Arity: 2, NoResult: true, Params: [3]Param{MutList, RefExpected}},
	"read_bytes":     {Allocation: NoAllocation, Op: ReadBytes, Arity: 2, Params: [3]Param{RefBytes, MutIndex}},
	"clear":          {Allocation: NoAllocation, Op: Clear, Arity: 1, NoResult: true, Params: [3]Param{MutListOrMap}},
	"copy_string":    {Allocation: TakesMemory, Op: CopyString, Arity: 2, Params: [3]Param{MutArena, RefUTF8}},
	"is_utf8":        {Allocation: NoAllocation, Op: IsUTF8, Arity: 1, Params: [3]Param{RefUTF8}},
	"dot":            {Allocation: NoAllocation, Op: Dot, Arity: 2},
	"cross":          {Allocation: NoAllocation, Op: Cross, Arity: 2},
	"sqrt":           {Allocation: NoAllocation, Op: Sqrt, Arity: 1},
	"load4":          {Allocation: NoAllocation, Op: LaneLoad, Arity: 2, LaneWidth: 4, Params: [3]Param{RefLaneSlice}},
	"load8":          {Allocation: NoAllocation, Op: LaneLoad, Arity: 2, LaneWidth: 8, Params: [3]Param{RefLaneSlice}},
	"store4":         {Allocation: NoAllocation, Op: LaneStore, Arity: 3, LaneWidth: 4, Params: [3]Param{MutLaneSlice}, NoResult: true},
	"store8":         {Allocation: NoAllocation, Op: LaneStore, Arity: 3, LaneWidth: 8, Params: [3]Param{MutLaneSlice}, NoResult: true},
	"any_of":         {Allocation: NoAllocation, Op: MaskReduce, Arity: 1, Operator: "|"},
	"all_of":         {Allocation: NoAllocation, Op: MaskReduce, Arity: 1, Operator: "&"},
	"count_of":       {Allocation: NoAllocation, Op: MaskReduce, Arity: 1, Operator: "+"},
}

// Lookup returns a function with operation Unknown for an undeclared name.
func Lookup(name string) Function { return functions[name] }

// Names returns the builtin function spellings so the C bracket depth test can
// check that every builtin has a test case.
func Names() iter.Seq[string] { return maps.Keys(functions) }

func (f Function) Param(i int) Param {
	return f.Params[i]
}

type Type struct {
	Primitive     bool
	VectorWidth   int
	Lanes         int64
	LaneElement   string
	Mask          bool
	Arity         int  // Maximum number of type arguments.
	OptionalFirst bool // The first argument may be omitted (Result[E]).
	StoresArgs    bool // Type arguments contribute to the enclosing layout.
}

func (t Type) AcceptsArity(n int) bool { return n == t.Arity || t.OptionalFirst && n == t.Arity-1 }

var Types = map[string]Type{
	"bool":         {Primitive: true},
	"i8":           {Primitive: true},
	"i16":          {Primitive: true},
	"i32":          {Primitive: true},
	"i64":          {Primitive: true},
	"u8":           {Primitive: true},
	"u16":          {Primitive: true},
	"u32":          {Primitive: true},
	"u64":          {Primitive: true},
	"f32":          {Primitive: true},
	"f64":          {Primitive: true},
	"Stop":         {},
	"Vec2":         {VectorWidth: 2},
	"Vec3":         {VectorWidth: 3},
	"Vec4":         {VectorWidth: 4},
	"f32x4":        {Lanes: 4, LaneElement: "f32"},
	"f32x8":        {Lanes: 8, LaneElement: "f32"},
	"i32x4":        {Lanes: 4, LaneElement: "i32"},
	"i32x8":        {Lanes: 8, LaneElement: "i32"},
	"u32x4":        {Lanes: 4, LaneElement: "u32"},
	"u32x8":        {Lanes: 8, LaneElement: "u32"},
	"f64x4":        {Lanes: 4, LaneElement: "f64"},
	"f64x8":        {Lanes: 8, LaneElement: "f64"},
	"boolx4":       {Lanes: 4, Mask: true},
	"boolx8":       {Lanes: 8, Mask: true},
	ast.StringName: {},
	ast.ArenaName:  {},
	ast.ListName:   {Arity: 1},
	ast.OptionName: {Arity: 1, StoresArgs: true},
	ast.ResultName: {Arity: 2, OptionalFirst: true, StoresArgs: true},
	ast.PoolName:   {Arity: 1},
	ast.SavesName:  {Arity: 1},
	ast.HandleName: {Arity: 1},
	ast.MapName:    {Arity: 2},
}

func Predeclared(name string) bool {
	_, isType := Types[name]
	return isType || name == NoneCase || Lookup(name).Op != Unknown
}
