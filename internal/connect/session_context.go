package connect

import "context"

// WhatsMeow uses the supplied context for the connection's read pump,
// handler queue, pairing acknowledgements and automatic reconnect. An HTTP
// request is only allowed to cancel the initial handshake, not the live
// WhatsApp session once the QR response has been returned.
func connectWithSessionContext(request, lifetime context.Context, connect func(context.Context) error) (context.CancelFunc, error) {
	if err := request.Err(); err != nil {
		return nil, err
	}
	session, cancel := context.WithCancel(lifetime)
	stop := context.AfterFunc(request, cancel)
	err := connect(session)
	stopped := stop()
	if err == nil && !stopped {
		err = request.Err()
		if err == nil {
			err = context.Canceled
		}
	}
	if err == nil {
		err = session.Err()
	}
	if err != nil {
		cancel()
		return nil, err
	}
	return cancel, nil
}
