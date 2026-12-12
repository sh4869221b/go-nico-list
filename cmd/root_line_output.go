package cmd

import (
	"bufio"
	"io"
)

const nicoWatchURLPrefix = "https://www.nicovideo.jp/watch/"

// outputWriteResult records the output count reported in the summary and any write error.
type outputWriteResult struct {
	count int
	err   error
}

// lineOutputWriter reuses bounded scratch space across batches of IDs.
type lineOutputWriter struct {
	out    io.Writer
	buffer []byte
}

// newLineOutputWriter prepares a writer for sorted or streaming line output.
func newLineOutputWriter(out io.Writer) lineOutputWriter {
	return lineOutputWriter{out: out, buffer: make([]byte, 0, 4096)}
}

// writeBatch counts complete records even when stdout accepts a partial write.
func (w lineOutputWriter) writeBatch(items []string, withURL bool) outputWriteResult {
	prefix := ""
	if withURL {
		prefix = nicoWatchURLPrefix
	}
	written, err := w.writeLines(items, prefix)
	written, err = flushOutput(w.out, written, err)
	if err != nil {
		lineOverhead := int64(len(prefix) + 1)
		count := 0
		for _, item := range items {
			written -= int64(len(item)) + lineOverhead
			if written < 0 {
				break
			}
			count++
		}
		return outputWriteResult{count: count, err: err}
	}
	return outputWriteResult{count: len(items)}
}

// flushOutput excludes bytes still buffered after a failed flush from the written count.
func flushOutput(out io.Writer, written int64, err error) (int64, error) {
	if buf, ok := out.(*bufio.Writer); ok {
		if flushErr := buf.Flush(); err == nil {
			err = flushErr
		}
		// A failed flush can leave a suffix buffered. Bytes already in
		// the buffer before this write precede the current output.
		written -= int64(buf.Buffered())
	}
	return written, err
}

// writeLines flushes the completed batch while retaining the buffer for reuse.
func (w lineOutputWriter) writeLines(items []string, prefix string) (int64, error) {
	buffer := w.buffer
	var written int64
	flush := func() error {
		n, err := w.out.Write(buffer)
		written += int64(n)
		if n < len(buffer) && err == nil {
			err = io.ErrShortWrite
		}
		buffer = buffer[:0]
		return err
	}
	for _, item := range items {
		if len(item) < cap(buffer)-len(buffer)-len(prefix) {
			buffer = append(buffer, prefix...)
			buffer = append(buffer, item...)
			buffer = append(buffer, '\n')
			continue
		}
		// Keep memory bounded even for an ID larger than the buffer.
		for _, part := range [...]string{prefix, item, "\n"} {
			for len(part) > cap(buffer)-len(buffer) {
				n := cap(buffer) - len(buffer)
				buffer = append(buffer, part[:n]...)
				if err := flush(); err != nil {
					return written, err
				}
				part = part[n:]
			}
			buffer = append(buffer, part...)
		}
	}
	if len(buffer) > 0 {
		err := flush()
		return written, err
	}
	return written, nil
}
