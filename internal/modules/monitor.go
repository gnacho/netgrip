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
	mu         sync.Mutex
	wanUp      *bool
	seenLoaded bool
	seen       []string        // remembered device MACs, oldest first (persisted)
	seenSet    map[string]bool // the same MACs, for lookup
	stopCh     chan struct{}
}

var monitorInstance *Monitor

func StartMonitor() {
	if monitorInstance != nil {
		return
	}
	m := &Monitor{
		seenSet: make(map[string]bool),
		stopCh:  make(chan struct{}),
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

// checkNewClients announces a device the first time it is ever seen. The seen
// set is persisted in seenClientsPath, so a device that leaves and comes back
// is not announced again. The file is written only when a new device appears,
// and on the first run after the update, which learns the connected devices
// and announces none.
func (m *Monitor) checkNewClients() {
	clients := ListClients("")

	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.seenLoaded {
		m.seenLoaded = true
		macs, found := loadSeenClients()
		m.rememberLocked(macs...)
		if !found {
			connected := make([]string, 0, len(clients))
			for _, c := range clients {
				connected = append(connected, c.MAC)
			}
			m.rememberLocked(connected...)
			if err := saveSeenClients(m.seen); err != nil {
				log.Printf("netgrip: save seen clients: %v", err)
			}
			return
		}
	}

	var newOnes []Client
	for _, c := range clients {
		if c.MAC != "" && !m.seenSet[c.MAC] {
			newOnes = append(newOnes, c)
			// Remember it now so a listing that repeats the MAC does not
			// announce it twice.
			m.rememberLocked(c.MAC)
		}
	}

	if len(newOnes) == 0 {
		return
	}

	if err := saveSeenClients(m.seen); err != nil {
		log.Printf("netgrip: save seen clients: %v", err)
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
