package handlers

import "testing"

// An ack counts only from the gateway the write went to: another
// organization's box may publish on its own result topic with any tag id.
func TestRecipeAckFromTheRightGatewayOnly(t *testing.T) {
	h := &RecipesHandler{ackWaiters: map[int]*pendingAck{}}
	ch := make(chan *writeAck, 2)
	h.ackWaiters[7] = &pendingAck{ch: ch, gatewayID: 3}

	h.takeAck("cmd/write/result/9", &writeAck{TagID: 7, Success: true})
	if len(ch) != 0 || h.ackWaiters[7] == nil {
		t.Fatal("an ack from another gateway was taken")
	}
	h.takeAck("cmd/write/result/3", &writeAck{TagID: 7, Success: true})
	if len(ch) != 1 || h.ackWaiters[7] != nil {
		t.Fatal("the gateway's own ack was not taken")
	}
	if resultTopicGateway("cmd/write/result/x") != 0 || resultTopicGateway("cmd/write/3") != 0 {
		t.Error("topic parsing")
	}
}
