// Package agentmanifest carries the manifest that installs the agent, so the hub can hand it out filled in.
package agentmanifest

import _ "embed"

// Manifest is agent.yaml, with example values for the image, the hub and the cluster.
//
//go:embed agent.yaml
var Manifest string
