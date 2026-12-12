# Log destination constraints

- A FIFO reader may be another process waiting for a real writer. Opening
  our own reader to unblock cancellation changes what that process observes.
  Retrying with file creation enabled can also replace an unlinked FIFO with
  a regular file.
- Keep Linux subprocess handling in the executable so embedded callers never
  need to re-execute the host program. The helper transfers a writable file
  descriptor, so preserve peer and FIFO identity checks and reap the child
  on cancellation. A helper failure must not silently redirect log output.
- In-process polling can miss short-lived readers. On macOS the Go file
  poller does not support FIFOs. Check the relevant platform before changing
  open or write behavior.
- The tests live with the callers. From the root run
  `go test . ./cmd -run 'FIFO|SIGTERM|LogFile'` on the relevant platform.
