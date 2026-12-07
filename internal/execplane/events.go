package execplane

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/event"
	"github.com/loykin/piper/internal/project"
)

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

// projectEvents streams this Member's events of one project as SSE
// (GET /projects/{p}/events on the Member router; the Home relays
// GET /api/projects/{p}/events to the owner). Infra events (no project)
// are never sent: they stay in-process for alerting.
func (p *App) projectEvents(c *gin.Context) {
	projectContext, _ := project.FromContext(c.Request.Context())
	events, cancel := p.events.Subscribe()
	defer cancel()

	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	c.Writer.Flush()

	ctx := c.Request.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-events:
			if ev.ProjectID != projectContext.ID {
				continue
			}
			if _, err := fmt.Fprintf(c.Writer, "id: %s\nevent: %s\ndata: %s\n\n", ev.ID, ev.Type, event.Encode(ev)); err != nil {
				return
			}
			c.Writer.Flush()
		}
	}
}
