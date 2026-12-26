package notify

import (
	"fmt"
	"strings"
)

// Event is something that happened, said in the language of each channel.
type Event struct {
	// Kind picks the sentence.
	Kind Kind
	// Name is the application, pipeline or cluster; Stage and Version only where they mean something.
	Name, Stage, Version, Detail string
	// Path is the page of the hub that shows it.
	Path string
}

// Kind is what happened.
type Kind string

// What can happen.
const (
	WaitingApproval Kind = "waitingApproval"
	AppFailing      Kind = "appFailing"
	AppRecovered    Kind = "appRecovered"
	PipelineFailing Kind = "pipelineFailing"
	PipelineOK      Kind = "pipelineRecovered"
	Deployed        Kind = "deployed"
	AgentLost       Kind = "agentLost"
	AgentBack       Kind = "agentBack"
	Test            Kind = "test"
)

var titles = map[string]map[Kind]string{
	"en": {
		WaitingApproval: "⏳ {name}: {version} is waiting for approval in {stage}",
		AppFailing:      "🔴 {name} is failing",
		AppRecovered:    "✅ {name} is healthy again",
		PipelineFailing: "🔴 The pipeline {name} is failing",
		PipelineOK:      "✅ The pipeline {name} works again",
		Deployed:        "🚀 {name} is running {version}",
		AgentLost:       "🔌 The agent of the cluster {name} disconnected",
		AgentBack:       "✅ The agent of the cluster {name} is connected again",
		Test:            "👋 This is a test from ProaCD: the channel {name} works",
	},
	"pt-BR": {
		WaitingApproval: "⏳ {name}: {version} está esperando aprovação em {stage}",
		AppFailing:      "🔴 {name} está com falha",
		AppRecovered:    "✅ {name} voltou ao normal",
		PipelineFailing: "🔴 A pipeline {name} está com falha",
		PipelineOK:      "✅ A pipeline {name} voltou a funcionar",
		Deployed:        "🚀 {name} está rodando {version}",
		AgentLost:       "🔌 O agente do cluster {name} desconectou",
		AgentBack:       "✅ O agente do cluster {name} voltou a conectar",
		Test:            "👋 Este é um teste do ProaCD: o canal {name} funciona",
	},
	"es": {
		WaitingApproval: "⏳ {name}: {version} espera aprobación en {stage}",
		AppFailing:      "🔴 {name} está fallando",
		AppRecovered:    "✅ {name} volvió a la normalidad",
		PipelineFailing: "🔴 El pipeline {name} está fallando",
		PipelineOK:      "✅ El pipeline {name} vuelve a funcionar",
		Deployed:        "🚀 {name} está ejecutando {version}",
		AgentLost:       "🔌 El agente del clúster {name} se desconectó",
		AgentBack:       "✅ El agente del clúster {name} se volvió a conectar",
		Test:            "👋 Esta es una prueba de ProaCD: el canal {name} funciona",
	},
}

// Message says an event in a language, with a link when the address of the hub is known.
func (e Event) Message(language, hubURL string) Message {
	words, ok := titles[language]
	if !ok {
		words = titles["en"]
	}
	m := Message{
		Title: strings.NewReplacer("{name}", e.Name, "{stage}", e.Stage, "{version}", e.Version).Replace(words[e.Kind]),
		Body:  e.Detail,
	}
	if hubURL != "" && e.Path != "" {
		m.URL = fmt.Sprintf("%s%s", strings.TrimRight(hubURL, "/"), e.Path)
	}
	return m
}
