package load

import "github.com/duycuong/rpg-mmo/shared/messages"

// The cap bounds both the retained history and its dedup index, independently of
// run duration. Overflow is explicit and prevents an event-assisted verdict.
const maxChurnEvents = 500000

type ChurnEvent struct {
	Tick       uint64                 `json:"tick"`
	TargetID   string                 `json:"target_id"`
	SourceID   string                 `json:"source_id,omitempty"`
	Type       messages.GameEventType `json:"type"`
	Amount     int32                  `json:"amount"`
	Ordinal    int                    `json:"ordinal"`
	ObserverID string                 `json:"observer_id"`
}

type churnEventKey struct {
	tick    uint64
	target  string
	typ     messages.GameEventType
	amount  int32
	ordinal int
}

// A decoder belongs to one connection, just like the wire interning table.
// Maps are reused; empty snapshots do not allocate anything here.
type churnEventDecoder struct {
	handles  map[uint32]string
	ordinals map[churnEventKey]int
}

func (d *churnEventDecoder) observe(a *churnAccounting, observer string, s messages.SnapshotMessage) {
	if a == nil {
		return
	}
	if d.handles == nil {
		d.handles = make(map[uint32]string)
	}
	if s.Full {
		clear(d.handles)
	}
	for _, e := range s.Entities {
		if e.Handle != 0 && e.ID != "" {
			d.handles[e.Handle] = e.ID
		}
	}
	if len(s.Events) == 0 {
		return
	}
	if d.ordinals == nil {
		d.ordinals = make(map[churnEventKey]int)
	}
	clear(d.ordinals)
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, e := range s.Events {
		if e.Type != messages.GameEventDamage && e.Type != messages.GameEventHeal {
			continue
		}
		target, source := e.TargetID, e.SourceID
		if target == "" {
			target = d.handles[e.Target]
		}
		if source == "" {
			source = d.handles[e.Source]
		}
		if !a.eventUsers[target] {
			continue
		}
		a.st.EventsObserved++
		// Every observer of the target receives its events in simulation order,
		// but an attacker outside that observer's AOI has no source handle.
		// Ordinals therefore group by target/type/amount, never by source.
		key := churnEventKey{tick: s.Tick, target: target, typ: e.Type, amount: e.Amount}
		ordinal := d.ordinals[key]
		d.ordinals[key]++
		key.ordinal = ordinal
		if index, ok := a.eventSeen[key]; ok {
			if a.st.Events[index].SourceID == "" && source != "" {
				a.st.Events[index].SourceID = source
			}
			continue
		}
		if len(a.st.Events) >= maxChurnEvents {
			a.st.EventsDropped++
			continue
		}
		a.eventSeen[key] = len(a.st.Events)
		a.st.Events = append(a.st.Events, ChurnEvent{Tick: s.Tick, TargetID: target, SourceID: source, Type: e.Type, Amount: e.Amount, Ordinal: ordinal, ObserverID: observer})
	}
}

func (a *churnAccounting) registerEventUser(id string) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.eventUsers == nil {
		a.eventUsers = make(map[string]bool)
		a.eventSeen = make(map[churnEventKey]int)
	}
	a.eventUsers[id] = true
	a.st.EventsSchema = "rpg-mmo.churn-events/v1"
}
