package modules

import (
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/gnacho/netgrip/internal/ubus"
)

const monitorInterval = 15 * time.Second

type Monitor struct {
	mu    sync.Mutex
	wanUp *bool
	// seen is every device already announced or learned, the longest unseen
	// first. Empty until it is loaded from seenDevicesPath.
	seen []string
	// relearn is set while no channel is on: nobody was watching, so the next
	// reading is learned instead of announced.
	relearn bool
	stopCh  chan struct{}
}

var monitorInstance *Monitor

func StartMonitor() {
	if monitorInstance != nil {
		return
	}
	m := &Monitor{
		stopCh: make(chan struct{}),
	}
	monitorInstance = m
	go m.run()
}

func StopMonitor() {
	if monitorInstance != nil {
		close(monitorInstance.stopCh)
		monitorInstance = nil
	}
}

func (m *Monitor) run() {
	ticker := time.NewTicker(monitorInterval)
	defer ticker.Stop()

	for {
		select {
		case <-m.stopCh:
			return
		case <-ticker.C:
			m.check()
		}
	}
}

func (m *Monitor) check() {
	if !anyChannelEnabled() {
		m.relearn = true
		return
	}

	m.checkWan()
	m.checkNewClients()
}

func (m *Monitor) checkWan() {
	wan, err := ubus.GetWanStatus()
	if err != nil {
		return
	}
	isUp := wan.Up

	m.mu.Lock()
	prev := m.wanUp
	m.wanUp = &isUp
	m.mu.Unlock()

	if prev == nil {
		return
	}

	wasUp := *prev
	if isUp == wasUp {
		return
	}

	if isUp {
		notifyAll("NetGrip",
			"✅ <b>NetGrip</b>\n🌐 WAN recovered — Internet connection restored",
			"✅ NetGrip\n🌐 WAN recovered - Internet connection restored",
			true)
	} else {
		notifyAll("NetGrip",
			"🔴 <b>NetGrip</b>\n🌐 WAN down — Internet connection lost",
			"🔴 NetGrip\n🌐 WAN down - Internet connection lost",
			true)
	}
}

// checkNewClients announces the devices that were never seen before. One that
// leaves and comes back is not new, not even after a restart.
func (m *Monitor) checkNewClients() {
	clients := ListClients("")

	m.mu.Lock()
	defer m.mu.Unlock()

	if len(m.seen) == 0 {
		m.seen = loadSeenDevices()
	}
	// With no list yet, everything connected would look new.
	learn := m.relearn || len(m.seen) == 0
	m.relearn = false

	var newOnes []Client
	m.seen, newOnes = markSeen(m.seen, clients)
	if len(newOnes) == 0 {
		return
	}
	// Only a new device is worth a write: this is flash.
	if err := saveSeenDevices(m.seen); err != nil {
		log.Printf("[monitor] save seen devices: %v", err)
	}
	if learn {
		return
	}

	for _, c := range newOnes {
		name := c.Name
		if name == "" {
			name = "Unknown device"
		}
		notifyAll("NetGrip",
			fmt.Sprintf("📱 <b>NetGrip</b>\nNew client: <b>%s</b>\nMAC: %s · %s", htmlEsc(name), c.MAC, c.Type),
			fmt.Sprintf("📱 NetGrip\nNew client: %s\nMAC: %s · %s", name, c.MAC, c.Type),
			false)
	}
}

// notifyAll sends one notification to every enabled channel (Telegram and
// ntfy), fail-silent: a channel outage never breaks the caller. telegramText
// is HTML (Telegram parse_mode), ntfyText is plain text (ntfy does not parse
// HTML) and title is the ntfy Title header.
func notifyAll(title, telegramText, ntfyText string, urgent bool) {
	tg := LoadTelegramConfig()
	if tg.Enabled && tg.BotToken != "" && tg.ChatID != "" {
		if err := SendTelegram(tg, telegramText, urgent); err != nil {
			log.Printf("[notify] telegram: %v", err)
		}
	}
	nt := LoadNtfyConfig()
	if nt.Enabled && nt.Topic != "" {
		if err := SendNtfy(nt, title, ntfyText, urgent); err != nil {
			log.Printf("[notify] ntfy: %v", err)
		}
	}
	em := LoadEmailConfig()
	if em.Enabled && em.Host != "" && em.To != "" {
		// subject: the short title plus the first line, so a mailbox list is
		// readable without opening the message.
		if err := emailSend(em, "NetGrip: "+title, ntfyText); err != nil {
			log.Printf("[notify] email: %v", err)
		}
	}
}

// emailSend is SendEmail, replaceable in tests so the notification fan-out can
// be asserted without an SMTP server.
var emailSend = SendEmail

// anyChannelEnabled reports whether at least one notification channel is
// configured, so the monitor can skip work when nothing would be notified.
func anyChannelEnabled() bool {
	tg := LoadTelegramConfig()
	if tg.Enabled && tg.BotToken != "" && tg.ChatID != "" {
		return true
	}
	nt := LoadNtfyConfig()
	if nt.Enabled && nt.Topic != "" {
		return true
	}
	em := LoadEmailConfig()
	return em.Enabled && em.Host != "" && em.To != ""
}
