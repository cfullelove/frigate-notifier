package events

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/example/frigate-notifier/internal/analysis"
	"github.com/example/frigate-notifier/internal/config"
	"github.com/example/frigate-notifier/internal/frigate"
	"github.com/example/frigate-notifier/internal/homeassistant"
	"github.com/example/frigate-notifier/internal/mqttclient"
)

type alarm struct{}

func (alarm) Current() homeassistant.AlarmState {
	return homeassistant.AlarmState{State: "armed", Available: true, UpdatedAt: time.Now()}
}

type fc struct {
	clips     int
	snapshots int
}

func (f *fc) Snapshot(context.Context, string) ([]byte, string, error) {
	f.snapshots++
	return []byte("x"), "image/jpeg", nil
}
func (f *fc) Clip(context.Context, string, string, string) (frigate.LocalMedia, error) {
	f.clips++
	return frigate.LocalMedia{}, nil
}

type ai struct {
	results []analysis.Result
}

func (a ai) Evaluate(context.Context, analysis.ReviewContext, []byte, string) []analysis.Result {
	return a.results
}
func (a ai) Applicable(analysis.ReviewContext) int { return len(a.results) }

func person(match bool) ai {
	return ai{results: []analysis.Result{{GateName: "Person", Match: match, Description: "person"}}}
}

type nt struct {
	photos, videos int
	captions       []string
}

func (n *nt) SendPhoto(_ context.Context, _ []byte, _, caption string) (int64, error) {
	n.photos++
	n.captions = append(n.captions, caption)
	return 1, nil
}
func (n *nt) SendVideo(context.Context, frigate.LocalMedia, string, int64) (int64, error) {
	n.videos++
	return 2, nil
}

type blockingAI struct {
	started chan struct{}
	release chan struct{}
}

func (a blockingAI) Evaluate(context.Context, analysis.ReviewContext, []byte, string) []analysis.Result {
	close(a.started)
	<-a.release
	return []analysis.Result{{GateName: "Person", Match: true, Description: "person"}}
}
func (a blockingAI) Applicable(analysis.ReviewContext) int { return 1 }

func testConfig(gates ...config.Gate) config.Config {
	return config.Config{
		Filter:     config.Filter{DefaultAction: "deny", Rules: []config.Rule{{Name: "ok", Action: "allow", AlarmStates: []string{"armed"}}}},
		Processing: config.Processing{EventTTL: time.Hour},
		Gates:      gates,
	}
}

func TestEndDuringAnalysisSendsOneClip(t *testing.T) {
	c := testConfig()
	f, n := &fc{}, &nt{}
	a := blockingAI{started: make(chan struct{}), release: make(chan struct{})}
	p := New(c, alarm{}, f, a, n, nil)
	newData := &mqttclient.ReviewData{ID: "r", ProfileName: "x", LinkedEvents: []mqttclient.LinkedEvent{{ID: "e", Camera: "cam"}}}
	endData := &mqttclient.ReviewData{ID: "r", StartTime: "1.1", EndTime: "2.2"}
	done := make(chan struct{})
	go func() {
		p.Handle(context.Background(), mqttclient.ReviewMessage{Type: "new", After: newData})
		close(done)
	}()
	<-a.started
	p.Handle(context.Background(), mqttclient.ReviewMessage{Type: "end", After: endData})
	close(a.release)
	<-done
	p.Handle(context.Background(), mqttclient.ReviewMessage{Type: "end", After: endData})
	if n.photos != 1 || n.videos != 1 || f.clips != 1 {
		t.Fatalf("photos=%d videos=%d clips=%d", n.photos, n.videos, f.clips)
	}
}

func TestPhotoAndSingleClip(t *testing.T) {
	c := testConfig()
	f := &fc{}
	n := &nt{}
	p := New(c, alarm{}, f, person(true), n, nil)
	d := &mqttclient.ReviewData{ID: "r", ProfileName: "x", LinkedEvents: []mqttclient.LinkedEvent{{ID: "e", Camera: "cam"}}}
	p.Handle(context.Background(), mqttclient.ReviewMessage{Type: "new", After: d})
	d.EndTime = "2.2"
	d.StartTime = "1.1"
	p.Handle(context.Background(), mqttclient.ReviewMessage{Type: "end", After: d})
	p.Handle(context.Background(), mqttclient.ReviewMessage{Type: "end", After: d})
	if n.photos != 1 || n.videos != 1 || f.clips != 1 {
		t.Fatalf("%d %d %d", n.photos, n.videos, f.clips)
	}
	if len(n.captions) != 1 || n.captions[0] != "person" {
		t.Fatalf("unexpected captions: %q", n.captions)
	}
}

func TestMultipleGatesSendOneCombinedCaption(t *testing.T) {
	c := testConfig(config.Gate{Name: "Person"}, config.Gate{Name: "Hot tub lid open"})
	f, n := &fc{}, &nt{}
	p := New(c, alarm{}, f, ai{results: []analysis.Result{
		{GateName: "Person", Match: false, Description: "no person"},
		{GateName: "Hot tub lid open", Match: true, Confidence: 0.92, Message: "The hot tub lid appears to be open."},
	}}, n, nil)
	d := &mqttclient.ReviewData{ID: "r", ProfileName: "x", LinkedEvents: []mqttclient.LinkedEvent{{ID: "e", Camera: "cam"}}}
	p.Handle(context.Background(), mqttclient.ReviewMessage{Type: "new", After: d})
	if n.photos != 1 || len(n.captions) != 1 {
		t.Fatalf("photos=%d captions=%q", n.photos, n.captions)
	}
	want := "Hot tub lid open (92%): The hot tub lid appears to be open."
	if n.captions[0] != want {
		t.Fatalf("caption=%q want %q", n.captions[0], want)
	}
}

func TestGateFailuresSuppressNotification(t *testing.T) {
	c := testConfig(config.Gate{Name: "Person"})
	f, n := &fc{}, &nt{}
	p := New(c, alarm{}, f, ai{results: []analysis.Result{{GateName: "Person", Err: errors.New("boom")}}}, n, nil)
	d := &mqttclient.ReviewData{ID: "r", ProfileName: "x", LinkedEvents: []mqttclient.LinkedEvent{{ID: "e", Camera: "cam"}}}
	p.Handle(context.Background(), mqttclient.ReviewMessage{Type: "new", After: d})
	if n.photos != 0 || f.snapshots != 1 {
		t.Fatalf("photos=%d snapshots=%d", n.photos, f.snapshots)
	}
}

func TestNoApplicableGatesSkipsSnapshot(t *testing.T) {
	c := testConfig()
	f, n := &fc{}, &nt{}
	p := New(c, alarm{}, f, ai{}, n, nil)
	d := &mqttclient.ReviewData{ID: "r", ProfileName: "x", LinkedEvents: []mqttclient.LinkedEvent{{ID: "e", Camera: "cam"}}}
	p.Handle(context.Background(), mqttclient.ReviewMessage{Type: "new", After: d})
	if n.photos != 0 || f.snapshots != 0 {
		t.Fatalf("photos=%d snapshots=%d", n.photos, f.snapshots)
	}
}
