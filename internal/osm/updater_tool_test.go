package osm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Buduje plik PBF i katalog replikacji z diffami 2 i 3; PBF jest na sekwencji 1.
const replicationFixture = `
import sys, os, gzip, datetime as dt
import osmium
from osmium.osm import mutable
root, url = sys.argv[1], sys.argv[2]
now = dt.datetime.now(dt.timezone.utc).replace(microsecond=0)
stamp = lambda days: (now - dt.timedelta(days=days)).strftime("%Y-%m-%dT%H:%M:%SZ")
pbf = os.path.join(root, "region.osm.pbf")
if os.path.exists(pbf): os.remove(pbf)
h = osmium.io.Header()
h.set("osmosis_replication_base_url", url)
h.set("osmosis_replication_sequence_number", "1")
h.set("osmosis_replication_timestamp", stamp(3))
w = osmium.SimpleWriter(pbf, header=h)
for i in range(1, 2001):
    w.add_node(mutable.Node(id=i, version=1, timestamp=stamp(3), location=(18.0 + i / 1e4, 54.0)))
w.close()
rep = os.path.join(root, "rep", "000", "000")
os.makedirs(rep)
def state(path, seq, days):
    open(path, "w").write("sequenceNumber=%d\ntimestamp=%s\n" % (seq, stamp(days).replace(":", "\\:")))
for seq in (1, 2, 3):
    state(os.path.join(rep, "%03d.state.txt" % seq), seq, 4 - seq)
    with gzip.open(os.path.join(rep, "%03d.osc.gz" % seq), "wt") as f:
        f.write('<osmChange version="0.6"><create><node id="%d" version="1" timestamp="%s" lat="54.5" lon="18.5"/></create></osmChange>' % (9000 + seq, stamp(4 - seq)))
state(os.path.join(root, "rep", "state.txt"), 3, 1)
`

const nodeIDsAbove9000 = `
import sys, osmium
class H(osmium.SimpleHandler):
    def node(self, n):
        if n.id > 9000: print(n.id, end=" ")
H().apply_file(sys.argv[1])
`

func TestUpdatePBFWithPyosmium(t *testing.T) {
	if _, err := exec.LookPath("pyosmium-up-to-date"); err != nil {
		t.Skip("pyosmium-up-to-date not installed")
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	srv := httptest.NewServer(http.FileServer(http.Dir(dir)))
	defer srv.Close()
	base := srv.URL + "/rep"

	for name, tc := range map[string]struct{ headerURL, configured string }{
		"same server":              {base, base},
		"header names other host":  {"http://mirror.invalid/rep", base},
		"publisher moved the path": {base, srv.URL + "/old"},
	} {
		t.Run(name, func(t *testing.T) {
			headerURL, base := tc.headerURL, tc.configured
			_ = os.RemoveAll(filepath.Join(dir, "rep"))
			if out, err := exec.CommandContext(ctx, "python3", "-c", replicationFixture, dir, headerURL).CombinedOutput(); err != nil {
				t.Fatalf("fixture: %v\n%s", err, out)
			}
			pbf := filepath.Join(dir, "region.osm.pbf")

			changed, err := updatePBF(ctx, "pyosmium-up-to-date", pbf, base)
			if err != nil || !changed {
				t.Fatalf("first update: changed=%v err=%v", changed, err)
			}
			out, err := exec.CommandContext(ctx, "python3", "-c", nodeIDsAbove9000, pbf).Output()
			want := "9002 9003"
			if headerURL != base && base != srv.URL+"/old" {
				want = "9001 9002 9003" // bez nagłówka start wyznacza czas ostatniego obiektu minus godzina
			}
			if err != nil || strings.TrimSpace(string(out)) != want {
				t.Fatalf("diffs not applied: %q err=%v", out, err)
			}

			changed, err = updatePBF(ctx, "pyosmium-up-to-date", pbf, base)
			if err != nil || changed {
				t.Fatalf("second update must be a no-op: changed=%v err=%v", changed, err)
			}
			if _, err := os.Stat(filepath.Join(dir, "region.update-tmp.osm.pbf")); !os.IsNotExist(err) {
				t.Fatalf("temporary file left behind: %v", err)
			}
		})
	}

	_ = os.RemoveAll(filepath.Join(dir, "rep"))
	if out, err := exec.CommandContext(ctx, "python3", "-c", replicationFixture, dir, base).CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v\n%s", err, out)
	}
	pbf := filepath.Join(dir, "region.osm.pbf")
	if err := os.Remove(filepath.Join(dir, "rep", "000", "000", "002.osc.gz")); err != nil {
		t.Fatal(err)
	}
	if _, err := updatePBF(ctx, "pyosmium-up-to-date", pbf, base); err == nil {
		t.Fatal("a missing diff must be an error, not an up-to-date file")
	}
	srv.Close()
	if _, err := updatePBF(ctx, "pyosmium-up-to-date", pbf, base); err == nil {
		t.Fatal("an unreachable replication server must be an error")
	}
}
