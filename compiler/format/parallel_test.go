package format

import "testing"

func TestParallelLayout(t *testing.T) {
	const source = `fn parts(n:i64)->i64 {
 return n
}
fn parallel(n:i64) {}
fn main(){
    if true {
  parallel p in parts ( parts (1,),1, ) {
   parallel ( p . start, )
  }
  parallel p in parts ( 2, 1,
 ) {
  parallel(p.len)
  }
 }
}
`
	const want = `fn parts(n: i64) -> i64 {
    return n
}

fn parallel(n: i64) {}

fn main() {
    if true {
        parallel p in parts(parts(1), 1) {
            parallel(p.start)
        }
        parallel p in parts(
            2,
            1,
        ) {
            parallel(p.len)
        }
    }
}
`
	for _, src := range []string{source, want} {
		got, d := Format([]byte(src))
		if d != nil || string(got) != want {
			t.Fatalf("Format = %q, %v, want %q", got, d, want)
		}
	}
}
