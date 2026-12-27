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
	if m.wanIsUp() {
		// Retry whatever was queued while no channel could take it, also
		// the notice sent with the WAN down (#1680).
		flushPendingNotifications()
	}
	m.checkNewClients()
}

func (m *Monitor) wanIsUp() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.wanUp != nil && *m.wanUp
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
		// The WAN-down notice was probably queued with no Internet to send
		// it: deliver it before the recovery so the story reads in order
		// (#1680).
		flushPendingNotifications()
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
	if len(m.seen) == 0 {
		m.seen = loadSeenDevices()
	}
	// With no list yet, everything connected would look new.
	learn := m.relearn || len(m.seen) == 0
	m.relearn = false

	var newOnes []Client
	m.seen, newOnes = markSeen(m.seen, clients)
	// Only a new device is worth a write: this is flash.
	if len(newOnes) > 0 {
		if err := saveSeenDevices(m.seen); err != nil {
			log.Printf("[monitor] save seen devices: %v", err)
		}
	}
	// The lock is released before notifying: a slow channel held it for the
	// whole send and delayed the monitor loop and every notice behind it
	// (#1680).
	m.mu.Unlock()

	if len(newOnes) == 0 || learn {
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

// pendingNotification is an alert no channel could take yet, kept for the
// next flush. The WAN-down notice ends up here on purpose: it is sent when
// there is no Internet, so it is usually lost unless it is queued and
// retried once the connection is back (#1680).
type pendingNotification struct {
	title, telegramText, ntfyText string
	urgent                        bool
	at                            time.Time
}

const notifyQueueMax = 20

var (
	notifyQueueMu sync.Mutex
	notifyQueue   []pendingNotification
)

// notifyAll sends one notification to every enabled channel (Telegram, ntfy,
// email and web push), fail-silent: a channel outage never breaks the caller. When no
// enabled channel takes it, the alert is queued for the next flush. telegramText
// is HTML (Telegram parse_mode), ntfyText is plain text (ntfy does not parse
// HTML) and title is the ntfy Title header.
func notifyAll(title, telegramText, ntfyText string, urgent bool) {
	if sendNotification(title, telegramText, ntfyText, urgent) {
		return
	}
	notifyQueueMu.Lock()
	defer notifyQueueMu.Unlock()
	notifyQueue = append(notifyQueue, pendingNotification{
		title: title, telegramText: telegramText, ntfyText: ntfyText, urgent: urgent, at: time.Now(),
	})
	if len(notifyQueue) > notifyQueueMax {
		notifyQueue = notifyQueue[len(notifyQueue)-notifyQueueMax:]
	}
}

// sendNotification sends to every enabled channel and reports whether one of
// them took it. With no channel configured it reports true: there is nothing
// to queue for a router that cannot notify at all.
func sendNotification(title, telegramText, ntfyText string, urgent bool) bool {
	attempted, sent := false, false
	tg := LoadTelegramConfig()
	if tg.Enabled && tg.BotToken != "" && tg.ChatID != "" {
		attempted = true
		if err := SendTelegram(tg, telegramText, urgent); err != nil {
			log.Printf("[notify] telegram: %v", err)
		} else {
			sent = true
		}
	}
	nt := LoadNtfyConfig()
	if nt.Enabled && nt.Topic != "" {
		attempted = true
		if err := SendNtfy(nt, title, ntfyText, urgent); err != nil {
			log.Printf("[notify] ntfy: %v", err)
		} else {
			sent = true
		}
	}
	em := LoadEmailConfig()
	if em.Enabled && em.Host != "" && em.To != "" {
		attempted = true
		// subject: the short title plus the first line, so a mailbox list is
		// readable without opening the message.
		if err := emailSend(em, "NetGrip: "+title, ntfyText); err != nil {
			log.Printf("[notify] email: %v", err)
		} else {
			sent = true
		}
	}
	if hasPushSubscriptions() {
		attempted = true
		if err := SendPush(title, ntfyText, urgent); err != nil {
			log.Printf("[notify] push: %v", err)
		} else {
			sent = true
		}
	}
	return sent || !attempted
}

// flushPendingNotifications retries the queued alerts in order and keeps the
// ones that still fail. The monitor calls it while the WAN is up.
func flushPendingNotifications() {
	notifyQueueMu.Lock()
	queue := notifyQueue
	notifyQueue = nil
	notifyQueueMu.Unlock()
	if len(queue) == 0 {
		return
	}
	var failed []pendingNotification
	for _, n := range queue {
		if !sendNotification(n.title, n.telegramText, n.ntfyText, n.urgent) {
			failed = append(failed, n)
		}
	}
	if len(failed) > 0 {
		notifyQueueMu.Lock()
		notifyQueue = append(failed, notifyQueue...)
		if len(notifyQueue) > notifyQueueMax {
			notifyQueue = notifyQueue[len(notifyQueue)-notifyQueueMax:]
		}
		notifyQueueMu.Unlock()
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
	if em.Enabled && em.Host != "" && em.To != "" {
		return true
	}
	return hasPushSubscriptions()
}
