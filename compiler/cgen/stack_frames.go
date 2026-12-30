package cgen

// LibraryStart and GlobalInit are the C symbols on the startup call chain.
const (
	LibraryStart = "chd_library_start"
	GlobalInit   = "chd_init_globals"
)

// StartupFrameLimit bounds the sum of reports on any startup call chain (35.10).
const StartupFrameLimit = 48 << 10

const (
	fixedHelperLimit = 4 << 10
	boundaryLimit    = 16 << 10
)

// StackFrames describes generated functions and the information needed to
// resolve report names, check startup call chains and rewrite C for retries.
type StackFrames struct {
	Symbols      map[string]Frame
	ExportLabels map[string]string // Assembly label to C identifier.
	Fillers      []ConstantFiller  // Library only, callees first, GlobalInit last.
	Inline       map[string]bool   // Functions always inlined in the first compilation (11.8).
}

type FrameKind uint8

const (
	FrameRuntime FrameKind = iota + 1
	FrameUser
	FrameExternal
	FrameExport
	FrameColumn
	FrameBytes
	FrameAttempt
	FrameFiller
)

type ReportRequirement uint8

const (
	OptionalReport ReportRequirement = iota
	AnyReport                        // A copy or piece suffices.
	ExactReport                      // The report must include the original symbol.
)

type Frame struct {
	Kind   FrameKind
	Limit  int64
	Report ReportRequirement
	Owner  string // Attempt reports count toward this function's limit.
}

func byteFrame() Frame {
	return Frame{Kind: FrameBytes, Limit: fixedHelperLimit, Report: AnyReport}
}
