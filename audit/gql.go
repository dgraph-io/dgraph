//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package audit

import (
	"net/http"
	"sync/atomic"

	"github.com/dgraph-io/dgraph/v25/x"
)

// AuditGQL records only the verified identity and outcome. The handler
// must not pass the request through the normal HTTP body recorder.
func AuditGQL(user string, ns uint64, status int) {
	if atomic.LoadUint32(&auditEnabled) == 0 {
		return
	}
	auditor.Audit(&AuditEvent{
		User: user, Namespace: ns, ServerHost: x.WorkerConfig.MyAddr,
		Endpoint: "/gql", ReqType: Http, Status: http.StatusText(status),
	})
}
