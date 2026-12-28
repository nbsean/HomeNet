<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
# Interrupting an apply operation

When `apply` is running, the transaction handler owns SIGINT and SIGTERM. The first signal during an interruptible phase cancels that phase. The transaction owner then runs recovery once. Duplicate signals must neither start a second recovery nor interrupt the process between recovery and its final exit.

Keep signal notification active until the process exits. Calling `signal.Reset` or `signal.Stop` too early can let a second signal terminate the process before it reports recovery status.

## How to read the result

- Exit 2 means the apply failed and recovery succeeded. Exit 3 means recovery failed. Keep the snapshot and transaction records and investigate before trying again.
- During commit, the transaction can finish even if the process returns 130 or 143. Read the current configuration and transaction state before deciding on further action.

The Go implementation is in `internal/txn/recovery.go`. The Linux test `TestSignalTermThenIntExit2Stress` in `internal/txn/apply_linux_test.go` sends SIGTERM followed by SIGINT during an interrupted apply and verifies the restored state and exit code. The commit case is covered separately in `internal/txn/commit_signal_linux_test.go`.
