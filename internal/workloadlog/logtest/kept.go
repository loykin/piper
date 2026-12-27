package logtest

import (
	"strings"
	"sync"
	"time"
)

// Record is one line a runtime keeps; Text has the line end if there was one.
type Record struct {
	Ts   time.Time
	Text string
}

// KeptLog is the log a fake runtime keeps of a container: a time for each line,
// a thousand of them in a second.
type KeptLog struct {
	mu      sync.Mutex
	changed *sync.Cond
	records []Record
	breaks  int
	ended   bool
}

func NewKeptLog() *KeptLog {
	k := &KeptLog{}
	k.changed = sync.NewCond(&k.mu)
	return k
}

func (k *KeptLog) change(f func()) {
	k.mu.Lock()
	defer k.mu.Unlock()
	f()
	k.changed.Broadcast()
}

func (k *KeptLog) Print(text string) {
	k.change(func() {
		for line := range strings.Lines(text) {
			// Text after an unfinished line goes on with it.
			if n := len(k.records); n > 0 && !strings.HasSuffix(k.records[n-1].Text, "\n") {
				k.records[n-1].Text += line
				continue
			}
			at := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC).Add(time.Duration(len(k.records)+1) * time.Millisecond)
			k.records = append(k.records, Record{Ts: at, Text: line})
		}
	})
}

func (k *KeptLog) Break() { k.change(func() { k.breaks++ }) }
func (k *KeptLog) End()   { k.change(func() { k.ended = true }) }

// Send writes the records from since on, with follow until the workload ends or
// the stream breaks. An unfinished line is held back while the workload runs.
func (k *KeptLog) Send(since time.Time, follow bool, write func(Record) error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	breaks := k.breaks
	for next := 0; ; {
		for ; next < len(k.records); next++ {
			r := k.records[next]
			if !k.ended && !strings.HasSuffix(r.Text, "\n") {
				break
			}
			if r.Ts.Before(since) {
				continue
			}
			k.mu.Unlock()
			err := write(r)
			k.mu.Lock()
			if err != nil {
				return
			}
		}
		if !follow || k.ended || k.breaks != breaks {
			return
		}
		k.changed.Wait()
	}
}
