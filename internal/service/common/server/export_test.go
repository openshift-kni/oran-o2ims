/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package server

import "net/http"

// Test-only exports for the shutdown paths, which Serve reaches only after a
// real listener starts.
var StopOnError = stopOnError

func ShutdownFunc(cfg Config) func(*http.Server) error { return cfg.shutdownFunc() }
