// Tests the launcher with simulated native and VM probe results.
package mesalaunch

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"testing/fstest"
)

func TestLaunch(t *testing.T) {
	tests := []struct {
		name        string
		nativeExit  int
		mesaExit    int
		appExit     int
		missingMesa bool
		wantCalls   []string
		wantErr     error
	}{
		{name: "native without Mesa payload", missingMesa: true, wantCalls: []string{ProbeNativeArg, "native GUI"}},
		{name: "unsupported native uses Mesa", nativeExit: ProbeUnsupported, wantCalls: []string{ProbeNativeArg, ProbeMesaArg, "Mesa GUI"}},
		{name: "unexpected native probe exit", nativeExit: ProbeFailed, wantCalls: []string{ProbeNativeArg}, wantErr: ErrNativeProbe},
		{name: "Mesa probe fails once", nativeExit: ProbeUnsupported, mesaExit: ProbeUnsupported, wantCalls: []string{ProbeNativeArg, ProbeMesaArg}, wantErr: ErrMesaProbe},
		{name: "missing Mesa payload", nativeExit: ProbeUnsupported, missingMesa: true, wantCalls: []string{ProbeNativeArg}, wantErr: ErrStage},
		{name: "GUI failure does not retry", appExit: 1, wantCalls: []string{ProbeNativeArg, "native GUI"}, wantErr: ErrApp},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cache := t.TempDir()
			payload := fstest.MapFS{
				Executable:           {Data: []byte("gui")},
				"opengl32.dll":       {Data: []byte("wgl")},
				"libgallium_wgl.dll": {Data: []byte("gallium")},
			}
			if tt.missingMesa {
				delete(payload, "libgallium_wgl.dll")
			}

			var calls []string
			err := launch(cache, "test", payload, func(ctx context.Context, exe string, mesa bool, args ...string) (int, error) {
				for _, name := range mesaFiles {
					path := filepath.Join(filepath.Dir(exe), name)
					if _, err := os.Stat(path); (mesa && err != nil) || (!mesa && !errors.Is(err, fs.ErrNotExist)) {
						t.Fatalf("unexpected DLL state for %s (Mesa=%t): %v", name, mesa, err)
					}
				}
				if len(args) == 1 {
					calls = append(calls, args[0])
					if _, ok := ctx.Deadline(); !ok {
						t.Fatal("graphics probe has no deadline")
					}
					if mesa {
						return tt.mesaExit, nil
					}
					return tt.nativeExit, nil
				}
				if mesa {
					calls = append(calls, "Mesa GUI")
				} else {
					calls = append(calls, "native GUI")
				}
				return tt.appExit, nil
			})
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("launch error = %v; want %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(calls, tt.wantCalls) {
				t.Fatalf("processes = %v; want %v", calls, tt.wantCalls)
			}
			remaining, err := os.ReadDir(cache)
			if err != nil || len(remaining) != 0 {
				t.Fatalf("staging files left behind: %v (error: %v)", remaining, err)
			}
		})
	}
}
