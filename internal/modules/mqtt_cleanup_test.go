package modules

import (
	"slices"
	"strings"
	"testing"

	"github.com/gonzalop/mq"
)

// Switching MQTT off or renaming the node left its retained state and Home
// Assistant discovery configs on the broker; clearing them with an empty
// retained payload is what makes Home Assistant drop the device (#1680).
func TestClearMQTTRetainedRemovesStateAndDiscovery(t *testing.T) {
	const node, version = "rt-old", "v1.2.3"
	topics := mqttRetainedTopics(node, version)
	ents := mqttDiscoveryEntities(node, version, "")
	if len(topics) != 1+len(ents) {
		t.Fatalf("retained topics = %d, want state plus %d discovery configs", len(topics), len(ents))
	}
	if topics[0] != stateTopic(node) {
		t.Errorf("first topic = %q, want the state topic %q", topics[0], stateTopic(node))
	}
	for _, topic := range topics {
		if strings.Contains(topic, "/command/") || topic == availabilityTopic(node) {
			t.Errorf("topic %q must not be cleared here", topic)
		}
	}

	oldDelete := mqttDeleteRetained
	t.Cleanup(func() { mqttDeleteRetained = oldDelete })
	var cleared []string
	mqttDeleteRetained = func(_ *mq.Client, topic string) { cleared = append(cleared, topic) }

	clearMQTTRetained(nil, node, version)
	if !slices.Equal(cleared, topics) {
		t.Fatalf("cleared = %v\nwant      %v", cleared, topics)
	}
}
