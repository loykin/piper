package app

import "github.com/loykin/piper/internal/event"

func (p *App) emitEvent(projectID, eventType string, fields map[string]any) {
	if p.events == nil {
		return
	}
	if projectID == "" {
		p.events.Publish(event.NewInfra(eventType, fields))
	} else {
		p.events.Publish(event.New(projectID, eventType, fields))
	}
}
