package terminal

import tea "charm.land/bubbletea/v2"

// Until the first output, all input belongs to the previous layout.
const awaitingPaint = ^uint64(0)

// BeginResize reports whether to save the current hit regions.
// Several resizes can arrive before the next frame is written.
func (p *OutputPace) BeginResize() bool {
	return p != nil && p.reads.Load() != 0 &&
		p.beforeResize.Swap(awaitingPaint) != awaitingPaint
}

// TrackInput reports whether clicks still belong to the previous layout.
// Account for every left press, including ones handled before a resize.
func (p *OutputPace) TrackInput(msg tea.Msg) bool {
	if p == nil {
		return false
	}
	if _, paste := msg.(tea.PasteMsg); paste {
		// Mouse-like sequences inside bracketed paste never dispatch clicks.
		p.presses.clear()
		p.reports.clear()
	}
	take := 0
	if click, ok := msg.(tea.MouseClickMsg); ok && click.Button == tea.MouseLeft {
		take = 1
	}
	limit := p.beforeResize.Load()
	if take == 0 && limit == 0 {
		return false
	}
	order := p.reads.Load()
	var first readCount
	if take != 0 || order > limit {
		// A split or unrecognized press falls back to the most recent read.
		first = p.presses.first(order, take)
		if first.order != 0 {
			order = first.order
		}
	}
	if take != 0 {
		p.press = first
		p.press.order = order
	}
	if limit == 0 || order <= limit {
		return limit != 0
	}
	p.beforeResize.CompareAndSwap(limit, 0)
	return false
}

// A terminal may already have input queued when the event loop and
// the reader wake up together. Include that read without waiting for it
// or consuming the data. A new press after painting uses the new layout.
func (p *OutputPace) markResizeOutput() {
	if p == nil || p.beforeResize.Load() != awaitingPaint {
		return
	}
	p.beforeResize.Store(p.readCutoff())
}

func (p *OutputPace) readCutoff() uint64 {
	cutoff := p.reads.Load()
	if p.inputWaiting() {
		cutoff++
	}
	// The reader may have drained the terminal during Poll.
	return max(cutoff, p.started.Load(), p.reads.Load())
}
