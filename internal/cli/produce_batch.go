package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/cli/dataflags"
	"github.com/worxbend/twi/internal/output"
	"github.com/worxbend/twi/internal/producer"
	"github.com/worxbend/twi/internal/textsafe"
)

// Why a producer input loop ended before its last record.
var (
	errBatchStopped   = errors.New("producer batch stopped")
	errBatchCancelled = errors.New("producer batch cancelled")
	errInputOpen      = errors.New("cannot open producer input file")
)

// produceBatch is one producer run: it sends each record, writes its receipts
// and keeps the counts behind the exit status. delivery is nil on --dry-run.
type produceBatch struct {
	o                producerOptions
	delivery         *producer.Service
	receipts         receiptWriter
	stderr           io.Writer
	successes, index int
	firstFailure     exitCode
	localIOFailure   bool
}

// run feeds each --message, else each record of the input files, to process.
func (b *produceBatch) run(ctx context.Context, stdin io.Reader) error {
	if len(b.o.messages) == 0 {
		return batchRecordReader{stdin: stdin, delimiter: b.o.delimiter}.forEach(ctx, b.o.files, b.process)
	}
	for _, message := range b.o.messages {
		if ctx.Err() != nil {
			return errBatchCancelled
		}
		if !b.process(ctx, []byte(message)) {
			return errBatchStopped
		}
	}
	return nil
}

// finish reports how the input loop ended and returns the batch exit status.
// An input failure's diagnostic keeps its cause, such as the path and errno
// of a file that would not open.
func (b *produceBatch) finish(ctx context.Context, err error) exitCode {
	switch {
	case err == nil:
		return b.exitCode(exitOK)
	case errors.Is(err, errBatchStopped):
		return b.exitCode(b.firstFailure)
	case errors.Is(err, errBatchCancelled):
		return b.exitCode(exitUnavailable)
	case errors.Is(err, errInputOpen):
		dataflags.Diagnostic(b.stderr, b.o.dataOptions, "input_error", err)
		return b.exitCode(exitLocalIO)
	case errors.Is(err, bufio.ErrTooLong):
		b.index++
		b.recordInvalid(ctx, automation.ProducerInput{}, errRecordTooLarge)
		dataflags.Diagnostic(b.stderr, b.o.dataOptions, "invalid_input", errRecordTooLarge)
		return b.exitCode(exitUsage)
	default:
		dataflags.Diagnostic(b.stderr, b.o.dataOptions, "input_error", fmt.Errorf("producer input read failed: %w", err))
		return b.exitCode(exitLocalIO)
	}
}

// exitCode is the exit status when the loop ends with terminal (PLAN §7):
// a local I/O failure first, then a mixed batch, then the first failure.
func (b *produceBatch) exitCode(terminal exitCode) exitCode {
	switch {
	case b.localIOFailure:
		return exitLocalIO
	case b.successes > 0 && (terminal != exitOK || b.firstFailure != exitOK):
		return exitPartialBatch
	case b.firstFailure != exitOK:
		return b.firstFailure
	default:
		return terminal
	}
}

// process handles one raw record and reports whether the batch goes on.
func (b *produceBatch) process(ctx context.Context, raw []byte) bool {
	b.index++
	if len(raw) == 0 && b.o.skipEmpty {
		return true
	}
	input, channels, err := validateProducerInput(raw, b.o)
	if err == nil && b.o.inputFormat == InputJSONL {
		err = b.warnLenientKeys(raw)
	}
	if err != nil {
		return b.recordInvalid(ctx, input, err)
	}
	for _, channel := range channels {
		if b.cancelled(ctx) {
			return false
		}
		receipt, outcome := b.newReceipt(channel, input), exitOK
		if !b.o.dryRun {
			var delivered producer.Outcome
			receipt, delivered = b.delivery.Deliver(ctx, producer.Message{Channel: channel, Text: input.Text, Reply: input.Reply, Action: input.Action})
			receipt.InputIndex, receipt.ClientID, outcome = b.index, input.ClientID, outcomeExit(delivered)
		}
		if !b.record(receipt, channel, outcome) {
			return false
		}
	}
	return true
}

// recordInvalid writes the invalid receipt of the current record.
func (b *produceBatch) recordInvalid(ctx context.Context, input automation.ProducerInput, err error) bool {
	if b.cancelled(ctx) {
		return false
	}
	receipt := b.newReceipt("", input)
	receipt.Status, receipt.DropReason = "invalid", &automation.DropReason{Code: "invalid_input", Message: err.Error()}
	return b.record(receipt, "", exitUsage)
}

// cancelled reports a done ctx, which counts as an unknown outcome.
func (b *produceBatch) cancelled(ctx context.Context) bool {
	if ctx.Err() == nil {
		return false
	}
	if b.firstFailure == exitOK {
		b.firstFailure = exitUnavailable
	}
	return true
}

func (b *produceBatch) newReceipt(channel string, input automation.ProducerInput) automation.SendResult {
	return automation.SendResult{SchemaVersion: 1, Type: automation.RecordTypeSendResult, InputIndex: b.index, ClientID: input.ClientID, Channel: automation.Channel{Login: channel}, Status: "validated"}
}

// record writes receipt and counts outcome. The batch stops after an output
// failure, and after any failure with --on-error stop.
func (b *produceBatch) record(receipt automation.SendResult, channel string, outcome exitCode) bool {
	b.localIOFailure = b.localIOFailure || outcome == exitLocalIO
	receipt.Transport, receipt.Authorization, receipt.ObservedAt = b.o.transport, b.o.authMode, time.Now().UTC()
	receipt.ForSourceOnly = b.o.deliverySettings().ForSourceOnly()
	if err := b.receipts.write(b.index, channel, receipt); err != nil {
		dataflags.Diagnostic(b.stderr, b.o.dataOptions, "output_failed", errors.New("cannot write producer receipt"))
		b.firstFailure, b.localIOFailure = exitLocalIO, true
		return false
	}
	if outcome == exitOK {
		b.successes++
		return true
	}
	if b.firstFailure == exitOK {
		b.firstFailure = outcome
	}
	return b.o.onError != OnErrorStop
}

// receiptWriter renders send receipts as JSONL or as one text line each.
type receiptWriter struct {
	out    io.Writer
	format string
}

func (w receiptWriter) write(index int, channel string, r automation.SendResult) error {
	out := output.CheckedWriter{Writer: w.out}
	if w.format == "jsonl" {
		return json.NewEncoder(out).Encode(r)
	}
	detail := r.MessageID
	if r.DropReason != nil {
		detail = r.DropReason.Code
	}
	_, err := fmt.Fprintf(out, "%d #%s %s %s\n", index, textsafe.Display(channel), r.Status, textsafe.Display(detail))
	return err
}

// batchRecordReader streams delimited producer records from stdin or files.
type batchRecordReader struct {
	stdin     io.Reader
	delimiter Delimiter
}

// forEach calls fn on each record of each file; "-" or none is stdin.
func (r batchRecordReader) forEach(ctx context.Context, files []string, fn func(context.Context, []byte) bool) error {
	if len(files) == 0 {
		files = []string{"-"}
	}
	for _, path := range files {
		if err := r.forEachFile(ctx, path, fn); err != nil {
			return err
		}
	}
	return nil
}

// forEachFile reads on its own goroutine, so a done ctx stops the batch
// even while a read blocks. A close error counts only after a clean EOF.
func (r batchRecordReader) forEachFile(ctx context.Context, path string, fn func(context.Context, []byte) bool) (err error) {
	reader := r.stdin
	var file *os.File
	if path != "-" {
		var openErr error
		file, openErr = os.Open(path)
		if openErr != nil {
			return fmt.Errorf("%w: %w", errInputOpen, openErr)
		}
		reader = file
	}
	readCtx, cancelRead := context.WithCancel(ctx)
	records := make(chan producerRead, 1)
	done := make(chan struct{})
	defer func() {
		cancelRead()
		if file != nil {
			if closeErr := file.Close(); err == nil {
				err = closeErr
			}
			<-done
		}
	}()
	go readProducerRecords(readCtx, reader, r.delimiter, records, done)
	for {
		select {
		case <-ctx.Done():
			return errBatchCancelled
		case record, open := <-records:
			switch {
			case !open:
				return nil
			case record.err != nil:
				return record.err
			case !fn(ctx, record.raw):
				return errBatchStopped
			}
		}
	}
}

func splitProducerNUL(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexByte(data, 0); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

type producerRead struct {
	raw []byte
	err error
}

func readProducerRecords(ctx context.Context, reader io.Reader, delimiter Delimiter, out chan<- producerRead, done chan<- struct{}) {
	defer close(done)
	defer close(out)
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), maxProduceRecord+2)
	if delimiter == DelimiterNUL {
		scanner.Split(splitProducerNUL)
	}
	for ctx.Err() == nil && scanner.Scan() {
		record := producerRead{raw: append([]byte(nil), scanner.Bytes()...)}
		select {
		case out <- record:
		case <-ctx.Done():
			return
		}
	}
	if err := scanner.Err(); err != nil && ctx.Err() == nil {
		select {
		case out <- producerRead{err: err}:
		case <-ctx.Done():
		}
	}
}
