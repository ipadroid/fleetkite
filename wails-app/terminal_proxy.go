package main

import (
	"errors"
	"time"

	"github.com/ipadroid/fleetkite/pkg/util"
)

type TerminalProxyState struct {
	Rules          []util.SSHForwardStatus `json:"rules"`
	Route          []util.SSHRouteHop      `json:"route"`
	AgentRequested bool                    `json:"agentRequested"`
	AgentForwarded bool                    `json:"agentForwarded"`
	AgentError     string                  `json:"agentError,omitempty"`
}

func (a *App) terminalService() (*terminalServer, error) {
	a.terminalMu.Lock()
	defer a.terminalMu.Unlock()
	if a.terminal == nil {
		return nil, errors.New("terminal service is unavailable")
	}
	return a.terminal, nil
}

// ReconnectTerminalTab preserves the logical tab while replacing the SSH connection.
func (a *App) ReconnectTerminalTab(token, agentMode string) (string, error) {
	server, err := a.terminalService()
	if err != nil {
		return "", err
	}
	return server.reconnectTab(token, agentMode)
}

// DuplicateQuickConnectTab issues an independent ticket for an unsaved SSH host.
func (a *App) DuplicateQuickConnectTab(token string) (string, error) {
	server, err := a.terminalService()
	if err != nil {
		return "", err
	}
	return server.duplicateQuickConnectTab(token)
}

func (s *terminalServer) duplicateQuickConnectTab(token string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	source := s.tickets[token]
	if source == nil || source.kind != terminalSessionSSHAdhoc || source.adhocConfig == nil {
		return "", errors.New("temporary SSH terminal is closed")
	}
	config := *source.adhocConfig
	return s.issueTicketLocked(&terminalTicket{
		kind:          terminalSessionSSHAdhoc,
		adhocConfig:   &config,
		adhocEndpoint: source.adhocEndpoint,
		forwardAgent:  source.forwardAgent,
	}, source.language)
}

func (s *terminalServer) reconnectTab(token, agentMode string) (string, error) {
	if agentMode != "" && agentMode != "on" && agentMode != "off" {
		return "", errors.New("unknown SSH agent mode")
	}
	s.mu.Lock()
	ticket := s.tickets[token]
	if ticket != nil && ticket.kind == terminalSessionLocal {
		s.mu.Unlock()
		return "", errors.New("local terminal sessions do not support reconnect")
	}
	if ticket == nil || (ticket.forwards == nil && ticket.adhocConfig == nil) || ticket.restarting || s.ctx.Err() != nil {
		s.mu.Unlock()
		return "", errors.New("terminal tab is closed or already reconnecting")
	}
	ticket.restarting = true
	done := ticket.done
	if ticket.cancel != nil {
		ticket.cancel()
	}
	s.mu.Unlock()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	if done != nil {
		select {
		case <-done:
		case <-timer.C:
			s.mu.Lock()
			ticket.restarting = false
			s.mu.Unlock()
			return "", errors.New("previous SSH connection has not closed yet; try reconnecting again")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ticket.restarting = false
	if s.tickets[token] != ticket || s.ctx.Err() != nil {
		return "", errors.New("terminal tab is closed")
	}
	if agentMode != "" {
		ticket.forwardAgent = agentMode == "on"
	}
	ticket.proxy.AgentRequested = ticket.forwardAgent
	ticket.proxy.AgentError = ""
	ticket.expires = time.Now().Add(terminalTicketTTL)
	return s.ticketURL(token, ticket.language, ticket.kind), nil
}

func (a *App) terminalForwardTab(token string) (*util.SSHForwards, TerminalProxyState, error) {
	server, err := a.terminalService()
	if err != nil {
		return nil, TerminalProxyState{}, err
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	ticket := server.tickets[token]
	if ticket == nil || ticket.kind != terminalSessionSSHHost || ticket.forwards == nil {
		return nil, TerminalProxyState{}, errors.New("terminal tab is closed")
	}
	return ticket.forwards, ticket.proxy, nil
}

func (a *App) GetTerminalProxyState(token string) (TerminalProxyState, error) {
	forwards, state, err := a.terminalForwardTab(token)
	if err == nil {
		state.Rules = forwards.Snapshot()
	}
	return state, err
}

func (a *App) SaveTerminalForward(token string, rule util.SSHForwardRule) error {
	forwards, _, err := a.terminalForwardTab(token)
	if err != nil {
		return err
	}
	return forwards.Save(rule)
}

func (a *App) ChangeTerminalForward(token, id, action string) error {
	forwards, _, err := a.terminalForwardTab(token)
	if err != nil {
		return err
	}
	return forwards.Action(id, action)
}

func (a *App) StopTerminalForwards(token string) error {
	forwards, _, err := a.terminalForwardTab(token)
	if err != nil {
		return err
	}
	return forwards.StopAll()
}

func (a *App) GetTerminalAgent() util.SSHAgentStatus {
	return util.InspectSSHAgent(a.ctx)
}
