package config

import (
	"maps"

	"github.com/loykin/piper/internal/settings"
)

// Describe is what System > Settings shows of the config, in the two planes of
// this process: what is set and when data is deleted, not every key. A secret is
// not told at all. What both planes read is told once: by the Home, or by the
// Member that has no Home here.
func Describe(c RootConfig) (control, execution settings.Sheet) {
	text := func(s *settings.Sheet, section, label, value string) {
		if value != "" {
			s.Add(section, settings.Text(label, value))
		}
	}
	own := &control
	if c.Deployment.Mode == DeploymentModeMember {
		own = &execution
		own.Add("Server", settings.Address("Home", c.Home.URL))
	} else {
		text(own, "Server", "Listens On", HTTPAddr(c))
		text(own, "Server", "Listens for Members On", c.Home.TunnelAddr)
		if c.Server.AllowInsecureTrustedMode && c.Server.AuthSigningKey == "" {
			own.Add("Server", settings.Text("Sign-In", "Off"))
		}
		if c.Server.DisableSignUp {
			own.Add("Server", settings.Text("Sign-Up", "Off"))
		}
		own.Add(settings.OldData, settings.Period("Sign-Ins and Federation Events Deleted After", c.Server.Retention.AuditTTL,
			"Who signed in, and changes to Members, in the database of the Home. Set server.retention.audit_ttl."))
	}
	text(own, "Server", "Data Folder", c.Server.DataDir)

	if c.Runtime.Type == "" {
		return control, execution
	}
	s := &execution
	text(s, "Runtime", "Kind", c.Runtime.Type)
	s.Add(settings.OldData,
		settings.Period("Files of a Run Deleted After", c.Server.Retention.ArtifactTTL,
			"Results, models and logs of a run, in the artifact store and the work folder. The run, its parameters and metrics stay. Set server.retention.artifact_ttl, or Data › Retention for one project."),
		settings.Period("All of a Run Deleted After", c.Server.Retention.RunTTL,
			"The files above, and the run itself with its parameters and metrics, in the database. Set server.retention.run_ttl, or Data › Retention for one project."),
		settings.Period("Records Deleted After", c.Server.Retention.RecordTTL,
			"Only history in the database: past states of notebooks and services, finished requests of AI agents, events already sent to MLflow. No run and no file. Set server.retention.record_ttl."),
	)
	if c.Stats.Metrics.ManageRetention {
		s.Add(settings.OldData, settings.Period("Metrics Deleted After", c.Stats.Metrics.Retention,
			"Only metric values such as loss, before their run goes, in the database or the external store for metrics. The run and its files stay. Set stats.metrics.retention."))
	}
	if len(c.Runtime.Namespaces) > 0 {
		s.Add("Runtime", settings.List("Namespaces", c.Runtime.Namespaces))
	}
	text(s, "Runtime", "Runner Image", c.Runtime.PipelineRunner.Image)
	return control, execution
}

// mask stands for a secret in a printed config.
const mask = "******"

// Redacted is c as it may be printed. The pod template stays, its secrets are
// references.
func Redacted(c RootConfig) RootConfig {
	for _, secret := range []*string{
		&c.Home.EnrollmentToken, &c.Server.MetricsToken, &c.Server.AuthSigningKey, &c.Server.WorkloadKey, &c.Server.SecretEncryptionKey,
		&c.Server.DB.Control.DSN, &c.Server.DB.Execution.DSN, &c.Storage.Token, &c.Stats.Metrics.Password, &c.Stats.Metrics.Token,
	} {
		if *secret != "" {
			*secret = mask
		}
	}
	for _, address := range []*string{&c.Storage.URL, &c.Stats.Metrics.URL, &c.Home.URL, &c.Runtime.WorkloadURL} {
		*address = settings.PublicAddress(*address)
	}
	c.Home.Members = maps.Clone(c.Home.Members)
	for id := range c.Home.Members {
		c.Home.Members[id] = mask
	}
	return c
}
