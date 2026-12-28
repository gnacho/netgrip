package modules

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestNetifydTableAggregation(t *testing.T) {
	tbl := newNetifydTable(256, 4096)

	// First flow identifies the application.
	tbl.setFlowApp("abc123", "YouTube", "HTTP/S", "")
	// Flow stats add bytes.
	tbl.addStats("abc123", 100, 200, 300, 10)
	tbl.addStats("abc123", 50, 70, 120, 5)

	// Another app.
	tbl.setFlowApp("def456", "QUIC", "QUIC", "")
	tbl.addStats("def456", 10, 20, 30, 1)

	apps := tbl.Apps()
	if len(apps) != 2 {
		t.Fatalf("expected 2 apps, got %d", len(apps))
	}

	// Sorted by bytes descending: YouTube first.
	if apps[0].Name != "YouTube" {
		t.Fatalf("expected first app YouTube, got %s", apps[0].Name)
	}
	if apps[0].Bytes != 420 {
		t.Fatalf("expected YouTube bytes 420, got %d", apps[0].Bytes)
	}
	if apps[0].Flows != 1 {
		t.Fatalf("expected YouTube flows 1, got %d", apps[0].Flows)
	}
	if apps[0].Packets != 15 {
		t.Fatalf("expected YouTube packets 15, got %d", apps[0].Packets)
	}

	if apps[1].Name != "QUIC" {
		t.Fatalf("expected second app QUIC, got %s", apps[1].Name)
	}
}

func TestNetifydTableUnknownDigest(t *testing.T) {
	tbl := newNetifydTable(256, 4096)
	// Stats without any flow mapping wait for an application name and land
	// on Unknown when the flow ends.
	tbl.addStats("no-flow", 1, 2, 3, 1)
	tbl.purgeFlow("no-flow", 1, 2, 3, 1)
	apps := tbl.Apps()
	if len(apps) != 1 || apps[0].Name != "Unknown" {
		t.Fatalf("expected Unknown app, got %+v", apps)
	}
	if apps[0].Bytes != 3 {
		t.Fatalf("expected 3 bytes, got %d", apps[0].Bytes)
	}
}

// #711: con nDPI sin nombre de aplicación, el dominio que vio netifyd es más
// útil que "Unknown".
func TestNetifydFallsBackToHostName(t *testing.T) {
	tbl := newNetifydTable(256, 4096)
	c := newNetifydSocketClient("", tbl)

	c.handleMessage(`{"type":"flow","flow":{"digest":"d2","detected_protocol_name":"","host_server_name":"netflix.com"}}`)
	c.handleMessage(`{"type":"flow_stats","flow":{"digest":"d2","local_bytes":10,"other_bytes":20,"total_bytes":30,"total_packets":2}}`)
	c.handleMessage(`{"type":"flow_purge","flow":{"digest":"d2","local_bytes":10,"other_bytes":20,"total_bytes":30,"total_packets":2}}`)

	apps := tbl.Apps()
	if len(apps) != 1 {
		t.Fatalf("expected one app, got %+v", apps)
	}
	if apps[0].Name != "netflix.com" || apps[0].Bytes != 30 {
		t.Fatalf("expected netflix.com with 30 bytes, got %+v", apps[0])
	}
}

// Un dominio no pisa el nombre de aplicación cuando nDPI sí lo conoce.
func TestNetifydHostNameKeepsApplication(t *testing.T) {
	tbl := newNetifydTable(256, 4096)
	c := newNetifydSocketClient("", tbl)

	c.handleMessage(`{"type":"flow","flow":{"digest":"d3","detected_application_name":"YouTube","host_server_name":"googlevideo.com"}}`)
	c.handleMessage(`{"type":"flow_stats","flow":{"digest":"d3","local_bytes":1,"other_bytes":1,"total_bytes":2,"total_packets":1}}`)
	c.handleMessage(`{"type":"flow_purge","flow":{"digest":"d3","local_bytes":1,"other_bytes":1,"total_bytes":2,"total_packets":1}}`)

	apps := tbl.Apps()
	if len(apps) != 1 || apps[0].Name != "YouTube" {
		t.Fatalf("expected YouTube, got %+v", apps)
	}
}

func TestNetifydTableEviction(t *testing.T) {
	tbl := newNetifydTable(2, 2)
	// Fill the apps table past the limit.
	tbl.setFlowApp("a", "AppA", "", "")
	tbl.addStats("a", 100, 0, 100, 1)
	tbl.setFlowApp("b", "AppB", "", "")
	tbl.addStats("b", 50, 0, 50, 1)
	tbl.setFlowApp("c", "AppC", "", "")
	tbl.addStats("c", 10, 0, 10, 1)

	apps := tbl.Apps()
	if len(apps) != 2 {
		t.Fatalf("expected 2 apps after eviction, got %d", len(apps))
	}
	got := map[string]bool{}
	for _, a := range apps {
		got[a.Name] = true
	}
	// The new app starts at zero bytes: evicting after inserting it always
	// threw it away (#1682). The smallest of the ones already there goes.
	if !got["AppC"] {
		t.Fatal("the new app AppC should have got in")
	}
	if got["AppB"] {
		t.Fatal("the smallest existing app AppB should have been evicted")
	}
	for _, a := range apps {
		if a.Name == "AppC" && (a.Bytes != 10 || a.Flows != 1) {
			t.Fatalf("AppC = %+v, want its 10 bytes and 1 flow", a)
		}
	}
}

// A flow table that is full drops the flow netifyd reported least recently,
// never the one that just arrived (#1682).
func TestNetifydTableEvictsTheLeastRecentlySeenFlow(t *testing.T) {
	tbl := newNetifydTable(16, 2)
	now := time.Now()
	tbl.flows["old"] = &netifydFlow{lastAt: now.Add(-3 * time.Minute)}
	tbl.flows["recent"] = &netifydFlow{lastAt: now.Add(-time.Minute)}

	tbl.setFlowApp("new", "AppNew", "", "")
	if _, ok := tbl.flows["old"]; ok {
		t.Fatal("the least recently seen flow was kept")
	}
	if _, ok := tbl.flows["new"]; !ok {
		t.Fatal("the flow that just arrived was evicted")
	}
	if _, ok := tbl.flows["recent"]; !ok {
		t.Fatal("the recent flow was evicted")
	}

	// Seeing a flow again makes it the newest; the other one is the victim.
	tbl.setFlowHost("recent", "example.com")
	tbl.flows["new"].lastAt = now.Add(-4 * time.Minute)
	tbl.setFlowHost("other", "example.org")
	if _, ok := tbl.flows["recent"]; !ok {
		t.Fatal("the flow that was just refreshed was evicted")
	}
	if _, ok := tbl.flows["new"]; ok {
		t.Fatal("the untouched flow was kept")
	}
	if _, ok := tbl.flows["other"]; !ok {
		t.Fatal("the new flow was evicted")
	}
}

// countFlowLocked also makes room before adding the app, so its own path is
// pinned as well as the one in creditLocked (#1682).
func TestCountFlowLockedKeepsTheNewApp(t *testing.T) {
	tbl := newNetifydTable(2, 16)
	tbl.creditLocked("AppA", 0, 10, 0, 10, 0)
	tbl.creditLocked("AppB", 0, 5, 0, 5, 0)

	tbl.countFlowLocked(&netifydFlow{}, "AppC")
	if _, ok := tbl.apps["AppC"]; !ok {
		t.Fatal("the new app AppC was evicted")
	}
	if _, ok := tbl.apps["AppB"]; ok {
		t.Fatal("the smallest app AppB should have been evicted")
	}
	if tbl.apps["AppC"].Flows != 1 {
		t.Fatalf("AppC flows = %d, want 1", tbl.apps["AppC"].Flows)
	}
}

func TestNetifydClientHandleMessage(t *testing.T) {
	tbl := newNetifydTable(256, 4096)
	c := newNetifydSocketClient("", tbl)

	c.handleMessage(`{"type":"flow","flow":{"digest":"d1","detected_application_name":"YouTube","detected_protocol_name":"TLS"}}`)
	c.handleMessage(`{"type":"flow_stats","flow":{"digest":"d1","local_bytes":100,"other_bytes":200,"total_bytes":300,"total_packets":10}}`)
	c.handleMessage(`{"type":"flow_purge","flow":{"digest":"d1","local_bytes":50,"other_bytes":70,"total_bytes":120,"total_packets":5}}`)

	apps := tbl.Apps()
	if len(apps) != 1 {
		t.Fatalf("expected 1 app, got %d", len(apps))
	}
	if apps[0].Name != "YouTube" {
		t.Fatalf("expected YouTube, got %s", apps[0].Name)
	}
	if apps[0].Bytes != 420 {
		t.Fatalf("expected 420 bytes, got %d", apps[0].Bytes)
	}
	if apps[0].Packets != 15 {
		t.Fatalf("expected 15 packets, got %d", apps[0].Packets)
	}
	if apps[0].Flows != 1 {
		t.Fatalf("expected 1 flow, got %d", apps[0].Flows)
	}
}

func TestNetifydTableTimeline(t *testing.T) {
	tbl := newNetifydTable(256, 4096)
	tbl.setFlowApp("d1", "YouTube", "", "")
	tbl.addStats("d1", 100, 200, 300, 10)
	tbl.setFlowApp("d2", "QUIC", "", "")
	tbl.addStats("d2", 10, 20, 30, 1)

	timeline := tbl.Timeline()
	if timeline.Totals.Total != 330 {
		t.Fatalf("expected totals total 330, got %d", timeline.Totals.Total)
	}
	if len(timeline.Top) != 2 {
		t.Fatalf("expected 2 top apps, got %d", len(timeline.Top))
	}
	if timeline.Top[0].Name != "YouTube" {
		t.Fatalf("expected top app YouTube, got %s", timeline.Top[0].Name)
	}
	if len(timeline.Buckets) != 1 {
		t.Fatalf("expected 1 bucket, got %d", len(timeline.Buckets))
	}
	bucket := timeline.Buckets[0]
	if len(bucket.Apps) != 2 {
		t.Fatalf("expected 2 apps in bucket, got %d", len(bucket.Apps))
	}
	if bucket.Apps["YouTube"].Total != 300 {
		t.Fatalf("expected YouTube bucket total 300, got %d", bucket.Apps["YouTube"].Total)
	}
}

func TestNetifydTableTimelineEviction(t *testing.T) {
	tbl := newNetifydTable(256, 4096)
	tbl.maxBuckets = 2
	tbl.setFlowApp("d1", "YouTube", "", "")

	base := time.Now().Unix() / int64(timelineBucketDuration.Seconds()) * int64(timelineBucketDuration.Seconds())
	// Inject buckets directly to avoid time dependency.
	tbl.buckets[base] = map[string]*NetifydBucket{"YouTube": {Total: 1}}
	tbl.buckets[base+300] = map[string]*NetifydBucket{"YouTube": {Total: 2}}
	tbl.buckets[base+600] = map[string]*NetifydBucket{"YouTube": {Total: 3}}

	timeline := tbl.Timeline()
	if len(timeline.Buckets) != 2 {
		t.Fatalf("expected 2 buckets after eviction, got %d", len(timeline.Buckets))
	}
	if timeline.Totals.Total != 5 {
		t.Fatalf("expected total 5 after eviction, got %d", timeline.Totals.Total)
	}
}

// Netifyd repite el total acumulado del flujo en cada mensaje: sumarlos
// inflaba el trafico (#620).
func TestNetifydTableCumulativeCountersCountOnce(t *testing.T) {
	tbl := newNetifydTable(256, 4096)
	tbl.setFlowApp("d1", "YouTube", "", "")
	tbl.addStats("d1", 400, 600, 1000, 10)
	tbl.addStats("d1", 400, 600, 1000, 10)
	tbl.addStats("d1", 400, 600, 1000, 10)

	apps := tbl.Apps()
	if len(apps) != 1 || apps[0].Bytes != 1000 {
		t.Fatalf("expected 1000 bytes, got %+v", apps)
	}
	if apps[0].Packets != 10 {
		t.Fatalf("expected 10 packets, got %d", apps[0].Packets)
	}
}

// nDPI suele dar el protocolo antes que la aplicacion: los bytes vistos en
// ese hueco tienen que acabar en la aplicacion, no quedarse en el protocolo.
func TestNetifydTableMovesPendingBytesToTheApplication(t *testing.T) {
	tbl := newNetifydTable(256, 4096)

	tbl.setFlowApp("d1", "", "HTTP/S", "")
	tbl.addStats("d1", 100, 200, 300, 5)
	if apps := tbl.Apps(); len(apps) != 0 {
		t.Fatalf("sin aplicacion no se contabiliza todavia: %+v", apps)
	}

	tbl.setFlowApp("d1", "youtube", "HTTP/S", "")
	apps := tbl.Apps()
	if len(apps) != 1 || apps[0].Name != "youtube" {
		t.Fatalf("expected youtube, got %+v", apps)
	}
	if apps[0].Bytes != 300 || apps[0].Flows != 1 {
		t.Fatalf("bytes/flows = %d/%d, want 300/1", apps[0].Bytes, apps[0].Flows)
	}

	tbl.addStats("d1", 100, 200, 500, 7)
	apps = tbl.Apps()
	if apps[0].Bytes != 500 {
		t.Fatalf("expected 500 bytes, got %d", apps[0].Bytes)
	}
}

// Un flujo que nunca recibe aplicacion acaba en su protocolo en vez de
// quedarse invisible para siempre.
func TestNetifydTablePendingFallsBackToTheProtocol(t *testing.T) {
	tbl := newNetifydTable(256, 4096)
	tbl.setFlowApp("d1", "", "SSH", "")
	tbl.addStats("d1", 10, 20, 30, 1)

	tbl.mu.Lock()
	tbl.flows["d1"].pendingAt = time.Now().Add(-2 * pendingFlushAfter)
	tbl.mu.Unlock()

	tbl.addStats("d1", 10, 20, 40, 2)
	apps := tbl.Apps()
	if len(apps) != 1 || apps[0].Name != "SSH" {
		t.Fatalf("expected SSH, got %+v", apps)
	}
	if apps[0].Bytes != 40 {
		t.Fatalf("expected 40 bytes, got %d", apps[0].Bytes)
	}
}

func TestAppLabelStripsTheNetifyNamespace(t *testing.T) {
	cases := map[string]string{
		"netify.youtube": "youtube",
		"netify.netflix": "netflix",
		"YouTube":        "YouTube",
		"netify.":        "netify.",
	}
	for in, want := range cases {
		if got := appLabel(in); got != want {
			t.Errorf("appLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNetifydClientStripsTheNamespace(t *testing.T) {
	tbl := newNetifydTable(256, 4096)
	c := newNetifydSocketClient("", tbl)
	c.handleMessage(`{"type":"flow","flow":{"digest":"d1","detected_application_name":"netify.youtube","detected_protocol_name":"HTTP/S"}}`)
	c.handleMessage(`{"type":"flow_stats","flow":{"digest":"d1","local_bytes":10,"other_bytes":20,"total_bytes":30,"total_packets":2}}`)

	apps := tbl.Apps()
	if len(apps) != 1 || apps[0].Name != "youtube" {
		t.Fatalf("expected youtube, got %+v", apps)
	}
}

// The category netifyd reports is kept with the application, so the interface
// can fall back to a category icon when it has no brand icon (#687).
func TestNetifydAppKeepsTheCategory(t *testing.T) {
	tbl := newNetifydTable(256, 4096)
	tbl.setFlowApp("cat1", "YouTube", "HTTP/S", "streaming")
	tbl.addStats("cat1", 0, 1024, 1024, 4)

	for _, a := range tbl.Apps() {
		if a.Name == "YouTube" {
			if a.Category != "streaming" {
				t.Fatalf("App category = %q, want streaming", a.Category)
			}
			return
		}
	}
	t.Fatal("YouTube not in the app table")
}

func TestNetifydTimelineCarriesTheCategory(t *testing.T) {
	tbl := newNetifydTable(256, 4096)
	tbl.setFlowApp("cat2", "GitHub", "HTTP/S", "admin")
	tbl.addStats("cat2", 0, 2048, 2048, 8)

	tl := tbl.Timeline()
	if len(tl.Top) != 1 {
		t.Fatalf("top = %d, want 1", len(tl.Top))
	}
	if tl.Top[0].Category != "admin" {
		t.Fatalf("top category = %q, want admin", tl.Top[0].Category)
	}
}

// netifyd 4.x manda category como objeto; con el parser viejo el mensaje
// entero se descartaba y todo quedaba en Unknown (#711).
func TestNetifydObjectCategoryKeepsApplication(t *testing.T) {
	tbl := newNetifydTable(256, 4096)
	c := newNetifydSocketClient("", tbl)

	c.handleMessage(`{"type":"flow","flow":{"digest":"d4","detected_application_name":"netify.github","detected_protocol_name":"TLS","host_server_name":"github.com","category":{"application":0,"domain":0,"protocol":14}}}`)
	c.handleMessage(`{"type":"flow_stats","flow":{"digest":"d4","local_bytes":10,"other_bytes":20,"total_bytes":30,"total_packets":2}}`)
	c.handleMessage(`{"type":"flow_purge","flow":{"digest":"d4","local_bytes":10,"other_bytes":20,"total_bytes":30,"total_packets":2}}`)

	apps := tbl.Apps()
	// appLabel quita el prefijo "netify.".
	if len(apps) != 1 || apps[0].Name != "github" || apps[0].Bytes != 30 {
		t.Fatalf("expected github with 30 bytes, got %+v", apps)
	}
}

// El formato de cadena antigua se sigue aceptando.
func TestNetifydStringCategoryStillParses(t *testing.T) {
	tbl := newNetifydTable(256, 4096)
	c := newNetifydSocketClient("", tbl)
	c.handleMessage(`{"type":"flow","flow":{"digest":"d5","detected_application_name":"YouTube","category":"streaming"}}`)
	c.handleMessage(`{"type":"flow_stats","flow":{"digest":"d5","local_bytes":1,"other_bytes":1,"total_bytes":2,"total_packets":1}}`)
	c.handleMessage(`{"type":"flow_purge","flow":{"digest":"d5","local_bytes":1,"other_bytes":1,"total_bytes":2,"total_packets":1}}`)
	apps := tbl.Apps()
	if len(apps) != 1 || apps[0].Category != "streaming" {
		t.Fatalf("expected the string category to survive, got %+v", apps)
	}
}

// A bucket keeps a bounded number of labels however many host names the LAN
// produces, and what it folds away still counts in the totals (#1599).
func TestNetifydTimelineBucketLabelsAreCapped(t *testing.T) {
	tbl := newNetifydTable(256, 4096)

	const flows = 20000
	for i := 0; i < flows; i++ {
		digest := fmt.Sprintf("d%d", i)
		tbl.setFlowHost(digest, fmt.Sprintf("h%d.example.org", i))
		tbl.purgeFlow(digest, 10, 20, 30, 1)
	}

	// One entry more than the cap is the overflow entry itself.
	for key, b := range tbl.buckets {
		if len(b) > tbl.maxApps+1 {
			t.Fatalf("bucket %d holds %d labels, want at most %d", key, len(b), tbl.maxApps+1)
		}
	}
	want := NetifydBucket{Local: 10 * flows, Other: 20 * flows, Total: 30 * flows}
	if got := tbl.Timeline().Totals; got != want {
		t.Fatalf("totals = %+v, want %+v", got, want)
	}
}

// What a full bucket folds away is not an application: it stays out of the
// top list and out of the per-bucket series, and only shows in the totals
// (#1599).
func TestNetifydTimelineOverflowStaysOutOfTheTop(t *testing.T) {
	tbl := newNetifydTable(3, 4096)
	bucket := bucketNow()
	for _, c := range []struct {
		label string
		bytes int64
	}{{"a", 100}, {"b", 50}, {"c", 30}, {"d", 10}, {"e", 5}} {
		tbl.creditLocked(c.label, bucket, c.bytes, 0, c.bytes, 1)
	}

	tl := tbl.Timeline()
	if got := timelineTopNames(tl); got != "a,b,c" {
		t.Fatalf("top = %q, want the three largest labels", got)
	}
	if len(tl.Buckets) != 1 || len(tl.Buckets[0].Apps) != 3 {
		t.Fatalf("expected one bucket with the three top labels, got %+v", tl.Buckets)
	}
	for _, name := range []string{"a", "b", "c"} {
		if _, ok := tl.Buckets[0].Apps[name]; !ok {
			t.Fatalf("bucket lost %q: %+v", name, tl.Buckets[0].Apps)
		}
	}
	if tl.Totals.Total != 195 || tl.Totals.Local != 195 {
		t.Fatalf("totals = %+v, want every byte counted (195)", tl.Totals)
	}
}

// A large flow that shows up when the bucket is already full displaces the
// smallest label instead of being folded away itself (#1599).
func TestNetifydTimelineLateLargeLabelIsNotFolded(t *testing.T) {
	tbl := newNetifydTable(3, 4096)
	bucket := bucketNow()
	tbl.creditLocked("a", bucket, 0, 100, 100, 1)
	tbl.creditLocked("b", bucket, 0, 50, 50, 1)
	tbl.creditLocked("c", bucket, 0, 30, 30, 1)
	tbl.creditLocked("late", bucket, 0, 1000, 1000, 1)

	tl := tbl.Timeline()
	if got := timelineTopNames(tl); got != "late,a,b" {
		t.Fatalf("top = %q, want the late download first and the smallest label gone", got)
	}
	if tl.Totals.Total != 1180 || tl.Totals.Other != 1180 {
		t.Fatalf("totals = %+v, want every byte counted (1180)", tl.Totals)
	}
}

func timelineTopNames(tl NetifydTimelineResponse) string {
	names := make([]string, 0, len(tl.Top))
	for _, a := range tl.Top {
		names = append(names, a.Name)
	}
	return strings.Join(names, ",")
}
