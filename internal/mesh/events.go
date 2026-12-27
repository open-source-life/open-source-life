package mesh

func (n *Node) subscribe() (chan Op, func()) {
	ch := make(chan Op, 64)
	n.mu.Lock()
	n.subscribers[ch] = struct{}{}
	n.mu.Unlock()
	return ch, func() {
		n.mu.Lock()
		delete(n.subscribers, ch)
		n.mu.Unlock()
	}
}

func (n *Node) broadcast(op Op) {
	n.mu.RLock()
	defer n.mu.RUnlock()
	for ch := range n.subscribers {
		select {
		case ch <- op:
		default:
		}
	}
}
