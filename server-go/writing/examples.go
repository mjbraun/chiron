package writing

// Worked examples: how each default pass is applied, on text that is not
// the writer's. They show the technique without rewriting the draft, so
// no wording of the model's reaches it.
var defaultExamples = map[string]string{
	"questions":           "Before: \"We moved the queue to Postgres.\" A reader asks: why not keep Redis? What happens to jobs in flight during the move?\nAfter: the piece answers both, where the reader first wonders.",
	"accuracy":            "Before: \"The outage lasted an hour.\" The incident report says 47 minutes.\nAfter: \"The outage lasted 47 minutes.\"",
	"sanding":             "Before: \"This is actually a really important change.\"\nAfter: \"This is an important change.\"",
	"real-actors":         "Before: \"A decision was reached by the team to delay the launch.\"\nAfter: \"The team decided to delay the launch.\"",
	"nominalizations":     "Before: \"We performed an investigation of the failure.\"\nAfter: \"We investigated the failure.\"",
	"empty-verbs":         "Before: \"The scheduler makes an assignment of each job to a worker.\"\nAfter: \"The scheduler assigns each job to a worker.\"",
	"characters":          "Before: \"The fact that the cache expired caused the slowdown.\"\nAfter: \"The cache expired, and the pages slowed down.\" The cache, a thing the reader can picture, is the subject; \"the fact that\" is gone.",
	"subject-verb":        "Before: \"The proxy, which we inherited from the old platform and patched twice last year, drops idle connections.\"\nAfter: \"We inherited the proxy from the old platform and patched it twice last year. It drops idle connections.\"",
	"verb-object":         "Before: \"We moved, after a week of testing in staging, the database.\"\nAfter: \"After a week of testing in staging, we moved the database.\"",
	"familiar-openings":   "Before: \"A rewrite of the billing code is what fixed the double charges. The double charges had cost us a month of refunds.\"\nAfter: \"The double charges cost us a month of refunds. A rewrite of the billing code fixed them.\"",
	"stress":              "Before: \"The migration took three weeks, which surprised everyone, mostly because of the old schema.\"\nAfter: \"The migration took three weeks, mostly because of the old schema.\" The point the reader keeps comes last.",
	"topic-flow":          "Before: \"The worker pulls a job. Retries are handled by a separate service. The worker then reports success.\"\nAfter: \"The worker pulls a job. If it fails, the worker hands it to the retry service. When it succeeds, the worker reports back.\" Every sentence opens on the worker.",
	"stress-flow":         "Before: \"We cut deploy times in half, according to last quarter's metrics.\"\nAfter: \"According to last quarter's metrics, we cut deploy times in half.\"",
	"topic-sentences":     "Before: a paragraph that walks through three outages and only says in its last line that they shared one cause.\nAfter: the paragraph opens \"Three outages this year had one cause,\" then walks through them.",
	"consistent-subjects": "Before: \"The agent restarts the VM. Then the daemon checks its health, and the process reports back.\"\nAfter: \"The agent restarts the VM. Then the agent checks its health and reports back.\"",
	"passive":             "Before: \"The certificates are rotated by the platform every 90 days.\"\nAfter: \"The platform rotates the certificates every 90 days.\"",
	"responsibility":      "Before: \"Mistakes were made in the rollout.\"\nAfter: \"We rolled out to every region at once, and that was a mistake.\"",
	"metadiscourse":       "Before: \"It is important to note that backups run nightly.\"\nAfter: \"Backups run nightly.\"",
	"throat-clearing":     "Before: \"In this post, we will talk about how we think about on-call. On-call is hard.\"\nAfter: \"On-call broke our team twice before we changed how we staff it.\"",
	"redundant":           "Before: \"Our future plans include completely eliminating the end result of manual deploys.\"\nAfter: \"We plan to eliminate manual deploys.\"",
	"vague-nouns":         "Before: \"There was an issue with the networking aspect of the situation.\"\nAfter: \"Packets to the database were dropped.\"",
	"vague-verbs":         "Before: \"The change impacts latency.\"\nAfter: \"The change cuts p99 latency from 900 ms to 200 ms.\"",
	"hedges":              "Before: \"This arguably tends to make deploys somewhat faster.\"\nAfter: \"This makes deploys faster.\" Keep a hedge only where you are in fact unsure.",
	"noun-stacks":         "Before: \"the edge proxy connection pool timeout setting\"\nAfter: \"how long the edge proxy keeps a pooled connection open\"",
	"overloaded":          "Before: \"We moved to Postgres, which was faster, and the team liked it, but the migration was hard, while support tickets went up.\"\nAfter: \"We moved to Postgres, and it was faster. The migration was hard, though, and support tickets went up while it ran.\"",
	"choppy":              "Before: \"The disk filled. The database stopped. Writes failed.\"\nAfter: \"The disk filled, so the database stopped and writes failed.\"",
	"parallelism":         "Before: \"The tool lets you deploy, rollbacks, and to scale.\"\nAfter: \"The tool lets you deploy, roll back and scale.\"",
	"comparisons":         "Before: \"The new scheduler is faster.\"\nAfter: \"The new scheduler places a machine in 2 seconds, against 9 for the old one.\"",
	"connections":         "Before: \"We added a cache. Latency went down.\" (Is it cause, or just sequence?)\nAfter: \"We added a cache, so latency went down.\"",
	"pronouns":            "Before: \"The proxy talks to the worker, and when it crashes, it retries.\" (Which crashes?)\nAfter: \"The proxy talks to the worker, and when the worker crashes, the proxy retries.\"",
	"dangling":            "Before: \"Having rebooted the host, the errors stopped.\"\nAfter: \"After we rebooted the host, the errors stopped.\"",
	"emphasis":            "Before: \"Downtime, which customers notice, is what we cut, by a lot.\"\nAfter: \"We cut the downtime customers notice by 90%.\" The stress lands on 90%.",
	"reorder":             "Before: the paragraph on why the old system failed comes after the paragraph describing the fix, so the fix answers a question not yet asked.\nAfter: the failure comes first; the fix follows it.",
}

func init() {
	for i := range DefaultPasses {
		DefaultPasses[i].Example = defaultExamples[DefaultPasses[i].ID]
	}
}
