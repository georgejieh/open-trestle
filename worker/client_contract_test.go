package worker_test

import (
	"github.com/georgejieh/da-yu/client"
	"github.com/georgejieh/da-yu/worker"
)

var _ worker.Control = (*client.Client)(nil)

var _ worker.NotificationControl = (*client.Client)(nil)
