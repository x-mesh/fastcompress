# fastcompress

English | [한국어](README.ko.md)

![Three decoders write the same line of a 100 MB log at gzip level 1 on an Apple M1 Pro. fastcompress takes 67.5 ms, klauspost 223 ms and compress/gzip 310 ms.](docs/why-fast/overview.svg)

fastcompress decodes and encodes gzip, DEFLATE and zstd data in Go, without cgo. On an Apple M1 Pro, it decodes a 100 MB log about 3.3 times faster than `klauspost/compress/gzip`, at the speed of the system zlib on macOS. On an Intel Xeon, its zstd decoder and encoder are faster than `klauspost/compress/zstd` on each file that we measured. Those files have 45 MB or more. For streams of a few KB, see [Short streams and random data](#short-streams-and-random-data).

[Why fastcompress is fast](#why-fastcompress-is-fast) tells how the code differs from `compress/gzip` and `klauspost/compress`.

| Package | Formats |
|---|---|
| `github.com/x-mesh/fastcompress/gzip` | gzip and raw DEFLATE |
| `github.com/x-mesh/fastcompress/zstd` | zstd |

## Install

```sh
go get github.com/x-mesh/fastcompress
```

fastcompress needs Go 1.24 or later. It has no dependencies.

### Move from fastgzip

Until v0.1.2, this module was `github.com/x-mesh/fastgzip`, with all the functions in one package. Change the imports as follows:

| fastgzip | fastcompress |
|---|---|
| `fastgzip.Gunzip`, `fastgzip.NewReader`, `fastgzip.Gzip` and the other gzip and DEFLATE names | the same names in the `gzip` package |
| `fastgzip.Unzstd` | `zstd.Decode` |
| `fastgzip.NewZstdReader`, `fastgzip.ZstdReader` | `zstd.NewReader`, `zstd.Reader` |
| `fastgzip.Zstd` | `zstd.Encode` |
| `fastgzip.NewZstdWriter`, `fastgzip.ZstdWriter` | `zstd.NewWriter`, `zstd.Writer` |

The zstd package has its own `ErrHeader`, `ErrChecksum` and `ErrCorrupt`. The error texts start with `gzip:` or `zstd:`.

## Use

The package names are `gzip` and `zstd`. If a file also imports `compress/gzip`, give one of the two imports another name:

```go
import (
	stdgzip "compress/gzip"

	"github.com/x-mesh/fastcompress/gzip"
)
```

`Reader` replaces `compress/gzip.Reader` for reads:

```go
z, err := gzip.NewReader(file)
if err != nil {
	return err
}
defer z.Close()
_, err = io.Copy(dst, z)
```

Call `Close` when you do not need the reader. `Close` gives the 1.3 MB of buffers back to a pool, and the next `NewReader` uses them again. `Reset` starts a new stream on the same reader.

A `Read` decodes approximately the quantity of data that it asks for, but not less than 4 KB. Each subsequent step decodes two times more data, to a maximum of 1 MB. Thus, a program that reads only the start of many streams does not decode all of each stream.

`Reader` implements `io.WriterTo`. `io.Copy` uses it to decode 1 MB at a time and to write the data directly from the buffer of the reader.

If the data is already in memory, use `Gunzip`:

```go
text, err := gzip.Gunzip(compressed)
```

`Gunzip` has no limit on the output. It allocates the size that the end of the input gives, but it ignores a size that is more than 1,032 times the input, which is the most that DEFLATE can give.

`Inflate(dst, src)` decodes one raw DEFLATE stream. It appends the result to `dst` and returns the number of input bytes it used.

`InflateLimit(dst, src, limit)` is `Inflate` with a limit on the output. If the output is more than `limit` bytes, it stops and returns the first `limit` bytes with `ErrTooLarge`. Use it for data from a source that you do not control. For example, `compress/flate` compresses 64 MB of zeros to 65 KB.

`InflateReader` reads a raw DEFLATE stream from an `io.Reader`, for example an entry of a zip file. `NewInflateReader`, `Read`, `WriteTo`, `Reset` and `Close` work like the methods of `Reader`. `InflateReader` can read more input than the stream. Thus, give it a reader that stops at the end of the stream. The readers that `archive/zip` gives to a decompressor stop there. To decode the entries of a `zip.Reader` `zr` with `InflateReader`, register it:

```go
zr.RegisterDecompressor(zip.Deflate, func(r io.Reader) io.ReadCloser {
	return gzip.NewInflateReader(r)
})
```

The errors are `ErrHeader`, `ErrChecksum`, `ErrCorrupt` and, from `InflateLimit`, `ErrTooLarge`. Truncated input gives `io.ErrUnexpectedEOF`. Before `Reader` returns that error, it returns all the bytes that it decoded.

## Compress

`Writer` replaces `compress/gzip.Writer`:

```go
z, err := gzip.NewWriterLevel(file, gzip.BestSpeed)
if err != nil {
	return err
}
if _, err := io.Copy(z, src); err != nil {
	return err
}
return z.Close()
```

`Close` writes the gzip trailer and gives the buffers back to a pool. `Close` does not close `file`. `Flush` writes all the data that the writer holds, so that a reader can decode it. `Reset` starts a new stream on the same writer.

If the data is already in memory, use `Gzip`:

```go
compressed, err := gzip.Gzip(text, gzip.DefaultCompression)
```

`Deflate(dst, src, level)` encodes one raw DEFLATE stream and appends it to `dst`.

The levels have the same values as in `compress/gzip`. `BestSpeed` is 1 and `BestCompression` is 9. `DefaultCompression` (-1) is level 6. `NoCompression` (0) writes stored blocks, and `HuffmanOnly` (-2) writes literals only.

If you do not call `Flush`, a `Writer` writes the same bytes as `Gzip` for the same input and level.

### Compress on more than one core

`GzipConcurrent` and `Writer.SetConcurrency` compress on more than one goroutine:

```go
compressed, err := gzip.GzipConcurrent(text, gzip.DefaultCompression, 0)
```

```go
z := gzip.NewWriter(file)
z.SetConcurrency(runtime.GOMAXPROCS(0)) // before the first Write
```

The input goes in chunks of approximately 1 MB. Each chunk uses the 32 KB before it as a dictionary, so the output has approximately the same size as the output of `Gzip`. The output does not change with the number of goroutines. For an input of 1 MB or less, it is the same as the output of `Gzip`. If you do not call `Flush`, a concurrent `Writer` writes the same bytes as `GzipConcurrent`.

A concurrent `Writer` holds up to two chunks of input and output for each goroutine. `GzipConcurrent` with a count of 0 uses `runtime.GOMAXPROCS(0)` goroutines.

## zstd

`zstd.Decode` decodes zstd data that is in memory:

```go
text, err := zstd.Decode(compressed)
```

`zstd.Reader` reads a zstd stream. `NewReader`, `Read`, `WriteTo`, `Reset` and `Close` work like the methods of `gzip.Reader`, but `WriteTo` writes one block of a maximum of 128 KB at a time:

```go
z, err := zstd.NewReader(file)
if err != nil {
	return err
}
defer z.Close()
_, err = io.Copy(dst, z)
```

`zstd.Encode` appends one zstd frame to `dst`. Level 1 is the fastest. Level 3 gives a better ratio, as `zstd -3` does. Levels below 3 use the method of level 1, and levels above 3 use the method of level 3.

```go
compressed := zstd.Encode(nil, data, 1)
```

`zstd.Writer` compresses a stream into one frame. Call `Close` to end the frame:

```go
w := zstd.NewWriter(file, 1)
if _, err := io.Copy(w, src); err != nil {
	return err
}
return w.Close()
```

Call `Close` on each `zstd.Reader` and `zstd.Writer`. It gives the buffers back to a pool, and the next `NewReader` or `NewWriter` uses them again. Thus, a program can make a new one for each short stream. A `Writer` gives its buffers back only if `Close` returns no error. `Reset` starts a new stream on the same reader or writer.

The decoders skip skippable frames. They do not support dictionaries. A `zstd.Reader` refuses a window larger than 128 MB, as the zstd library does by default. A bad magic number gives `zstd.ErrHeader`, a bad content checksum gives `zstd.ErrChecksum`, and other bad data gives `zstd.ErrCorrupt`.

With more than one CPU, the zstd code uses a second goroutine for 1 MB of data or more. `zstd.Reader`, and `zstd.Decode` on arm64, use a third goroutine. `zstd.Writer` always uses a second goroutine, except for a stream of less than 128 KB without a `Flush`. This makes one call faster, but it uses more CPU time. Set `GOMAXPROCS=1` to use one goroutine. A write error of the writer under a `zstd.Writer` shows at the next `Flush` or `Close`.

## API differences from compress/gzip

These items apply to the `gzip` package.


- `Reader` does not give the header fields (`Name`, `Comment`, `ModTime`).
- `Reader` always reads concatenated members as one stream. It has no `Multistream` switch.
- `Writer` does not write the header fields (`Name`, `Comment`, `ModTime`). The OS field is 255 (unknown), as in `compress/gzip`.
- The compressed bytes are not the same as the output of `compress/gzip`.

## Performance

### gzip decompression

The table shows the median time of 11 runs in milliseconds. The machine is an Apple M1 Pro with macOS 27 and Go 1.27.3. Each decoder reads through a 1 MB `bufio.Reader` with 64 KB reads. The files are a 100 MB synthetic application log, a 45 MB tar of Go binaries and a 61 MB tar of Go source, at gzip levels 1 and 6. The zstd section uses the same files.

| File | Size | compress/gzip | klauspost v1.20.3 | fastcompress |
|---|---|---|---|---|
| Log, level 1 | 100 MB | 310 | 223 | 67.5 |
| Log, level 6 | 100 MB | 265 | 193 | 70.2 |
| Binaries, level 1 | 45 MB | 252 | 178 | 62.7 |
| Binaries, level 6 | 45 MB | 218 | 152 | 56.7 |
| Source, level 1 | 61 MB | 222 | 156 | 51.1 |
| Source, level 6 | 61 MB | 187 | 132 | 46.0 |

For comparison, Apple's libz 1.2.12 decodes the log at level 1 in 66.1 ms with one C `inflate` call. `Gunzip` decodes it in 62.7 ms. On Linux arm64 (Docker on the same Mac), the `Reader` time for this file is 66.7 ms. On the same machine, klauspost needs 222 ms, and Debian zlib 1.3.1 needs 178 ms through Python.

The next table is for amd64. The machine is an Intel Xeon Silver 4112 (4 cores, 8 threads) with Linux and Go 1.27.1. The table shows the median time of 11 runs in milliseconds, with the same `Reader` setup. The files are the files of the table above. The "Go loop" column is fastcompress with `-tags purego`, which turns off the assembly.

| File | Size | compress/gzip | klauspost v1.20.3 | fastcompress, Go loop | fastcompress |
|---|---|---|---|---|---|
| Log, level 1 | 100 MB | 532 | 389 | 161.0 | 106.5 |
| Log, level 6 | 100 MB | 480 | 335 | 148.0 | 115.3 |
| Binaries, level 1 | 45 MB | 421 | 311 | 133.8 | 98.8 |
| Binaries, level 6 | 45 MB | 361 | 270 | 114.9 | 86.9 |
| Source, level 1 | 61 MB | 371 | 274 | 116.8 | 78.6 |
| Source, level 6 | 61 MB | 304 | 227 | 99.4 | 72.8 |

For comparison, libdeflate 1.19 decodes the log at level 1 in 96.0 ms with one C call. `Gunzip` decodes it in 107.5 ms, and in 156.8 ms without the assembly.

A scan can read only the start of each stream. The next table shows the time to read the first 8,000 bytes of 65,536 raw DEFLATE streams with one reader and `Reset`. Each stream is 1 MB of zeros, which `compress/flate` compressed at level 9 to 1,034 bytes. `Reader` reads the same streams with a gzip header and trailer. Each decoder uses one goroutine. The table shows the median time in seconds, of 5 runs on the M1 and 7 runs on the Xeon.

| Machine | compress/flate | `Reader` | `InflateReader` |
|---|---|---|---|
| Apple M1 Pro | 0.42 | 0.16 | 0.13 |
| Intel Xeon Silver 4112 | 0.81 | 0.27 | 0.18 |

To measure your own files, run the benchmark tool. It also makes sure that all the decoders give the same output.

```sh
cd bench
go run . -stream -n 9 /path/to/*.gz
```

### gzip compression

We compared fastcompress with `klauspost/compress/gzip` at all levels on large files. At levels 1-3, fastcompress needs 3-19% less time. At levels 4-9, it needs from 29% less to 10% more time. It needs more time only for the binaries at levels 4 and 6, and for the log at levels 6 and 7. The output size is approximately the same. On 8 goroutines, `GzipConcurrent` needs 3.9-5.6 times less time than `Gzip`, with the same output size to 0.001%. The table shows levels 1, 6 and 9.

The table shows the median time of 5 runs in milliseconds, and the output size in percent of the input. The machine is an Intel Xeon Silver 4112 (4 cores, 8 threads) with Linux and Go 1.27.1. Each compressor gets all the data in memory. The last column is `GzipConcurrent` on 8 goroutines. The other compressors use one goroutine. We did not compare with `klauspost/pgzip`. The fastcompress column is `Gzip`. In this benchmark, a `Writer` that gets all the data in one `Write` needs up to 12% more time than `Gzip`.

| File | Level | compress/gzip | klauspost v1.20.3 | fastcompress | fastcompress, 8 goroutines |
|---|---|---|---|---|---|
| Go source files, 50 MB | 1 | 284 (21.46%) | 238 (21.46%) | 209 (21.19%) | 51 (21.19%) |
| Go binaries, 30 MB | 1 | 298 (44.99%) | 239 (44.99%) | 210 (44.09%) | 54 (44.09%) |
| Generated access log, 100 MB | 1 | 589 (22.83%) | 492 (22.83%) | 418 (22.61%) | 93 (22.61%) |
| Go source files, 50 MB | 6 | 556 (17.67%) | 435 (17.67%) | 409 (17.66%) | 103 (17.66%) |
| Go binaries, 30 MB | 6 | 564 (39.91%) | 457 (39.91%) | 478 (39.65%) | 120 (39.65%) |
| Generated access log, 100 MB | 6 | 1172 (20.08%) | 955 (20.08%) | 987 (20.24%) | 244 (20.24%) |
| Go source files, 50 MB | 9 | 2921 (16.92%) | 2880 (16.92%) | 2492 (16.88%) | 538 (16.88%) |
| Go binaries, 30 MB | 9 | 3870 (38.76%) | 3235 (38.76%) | 2366 (38.71%) | 468 (38.71%) |
| Generated access log, 100 MB | 9 | 6676 (17.90%) | 6367 (17.90%) | 6130 (18.08%) | 1098 (18.08%) |

In Go 1.27, `compress/gzip` gives the same sizes as klauspost.

For small inputs, the table shows the time in microseconds of one `Gzip` call, of one fastcompress `Writer` and of one klauspost `Writer`. Each `Writer` is reset for each input. Each input is the next part of a 100 MB synthetic log, because the CPU learns an input that a benchmark compresses again. The values are medians of 5 runs on the Xeon with v0.7.1.

| Input | Level | klauspost v1.20.3 | `Gzip` | `Writer` |
|---|---|---|---|---|
| 1 KB | 1 | 19.1 | 16.1 | 14.7 |
| 8 KB | 1 | 56.1 | 52.3 | 47.7 |
| 64 KB | 1 | 342 | 342 | 322 |
| 1 KB | 6 | 22.8 | 22.5 | 21.6 |
| 8 KB | 6 | 91.3 | 108.9 | 100.0 |
| 64 KB | 6 | 666 | 748 | 752 |

The 768 KB of hash tables at level 6 is not the cause: on the Xeon, tables 16 times smaller gave the same times. `Gzip` allocates its output for each call, and a `Writer` allocated a new output buffer for each stream. A `Writer` now keeps its buffer after `Reset`, and with 8 KB inputs it takes 9% less time than before. With an output buffer that the caller uses again, `Deflate` at level 6 took about 15% longer than klauspost for 8 KB and 64 KB of the log on the Xeon. Level 6 puts each position of a match into the hash tables, and this is most of the difference: with each second position, as at level 5, fastcompress and klauspost used about the same number of CPU cycles for each byte. Level 6 keeps each position, because the output for Go source files and Go binaries is then smaller by 0.1-0.3% of the input. Inputs of 64 KB or less had one more cost. A new stream does not clear the hash tables, and the entries of the stream before it passed the first of the two checks of a candidate. At the start of a stream, old and new entries mix, and the CPU predicted these branches badly: for 8 KB streams of different data, fastcompress had 616 branch misses for each KB and klauspost 414. Now the first check rejects all old entries, and fastcompress has 422. At level 6 on the Xeon, streams of different log data use 16% fewer CPU cycles at 4 KB, 15% fewer at 16 KB and 7% fewer at 64 KB, and the output is the same.

The next table is for the Apple M1 Pro with macOS 27 and Go 1.27.4. Each stream gets the next piece of the input, because the CPU learns an input that a benchmark compresses again. `Deflate` writes into an output buffer that the caller uses again, and the klauspost `Writer` is reset for each stream. The table shows the median of 14 runs in nanoseconds for each byte. The binaries are a tar of the Go installation of the Mac. Other programs also ran on the machine.

| Input | Level | Stream | v0.7.0 | v0.7.1 | klauspost v1.20.3 |
|---|---|---|---|---|---|
| Log | 1 | 4 KB | 3.69 | 3.11 | 4.83 |
| Log | 1 | 16 KB | 2.66 | 2.21 | 3.08 |
| Log | 1 | 64 KB | 2.34 | 2.17 | 2.76 |
| Log | 1 | 1 MB | 2.19 | 2.16 | 2.74 |
| Log | 6 | 4 KB | 7.26 | 5.60 | 6.58 |
| Log | 6 | 16 KB | 6.10 | 5.02 | 5.07 |
| Log | 6 | 64 KB | 5.51 | 5.13 | 5.26 |
| Log | 6 | 1 MB | 5.17 | 5.07 | 5.23 |
| Go binaries | 1 | 4 KB | 5.79 | 5.06 | 8.23 |
| Go binaries | 1 | 16 KB | 3.88 | 3.31 | 4.82 |
| Go binaries | 1 | 64 KB | 3.38 | 3.14 | 4.06 |
| Go binaries | 1 | 1 MB | 3.31 | 3.24 | 4.28 |
| Go binaries | 6 | 4 KB | 11.93 | 8.23 | 10.71 |
| Go binaries | 6 | 16 KB | 9.59 | 6.83 | 8.03 |
| Go binaries | 6 | 64 KB | 8.55 | 7.66 | 8.26 |
| Go binaries | 6 | 1 MB | 8.01 | 7.99 | 8.76 |

On arm64, we used the Apple M1 Pro with macOS 27 and Go 1.27.3, and the files of the gzip decompression table. Each value is the median of 5 runs. At levels 1, 6 and 9, fastcompress needs 8-32% less time than klauspost. On 10 goroutines, `GzipConcurrent` needs 6.2-7.4 times less time than `Gzip`. A `Writer` that gets all the data in one `Write` needs up to 4% more time than `Gzip`.

| File | Level | compress/gzip | klauspost v1.20.3 | fastcompress | fastcompress, 10 goroutines |
|---|---|---|---|---|---|
| Log | 1 | 271 (18.17%) | 234 (18.17%) | 158 (17.83%) | 24 (17.83%) |
| Binaries | 1 | 234 (40.92%) | 197 (40.92%) | 149 (40.03%) | 22 (40.03%) |
| Source | 1 | 214 (27.68%) | 184 (27.68%) | 141 (26.32%) | 23 (26.31%) |
| Log | 6 | 545 (15.95%) | 456 (15.95%) | 396 (16.23%) | 56 (16.22%) |
| Binaries | 6 | 446 (36.40%) | 380 (36.40%) | 351 (36.17%) | 51 (36.18%) |
| Source | 6 | 412 (23.10%) | 346 (23.10%) | 299 (23.06%) | 43 (23.06%) |
| Log | 9 | 2391 (14.66%) | 2117 (14.66%) | 1837 (14.83%) | 250 (14.83%) |
| Binaries | 9 | 3862 (35.52%) | 3013 (35.52%) | 2171 (35.38%) | 320 (35.38%) |
| Source | 9 | 3219 (22.38%) | 2718 (22.38%) | 2316 (22.28%) | 374 (22.28%) |

To measure compression, give the uncompressed files and a level to the benchmark tool. It decodes each output with `compress/gzip` and compares it with the input.

```sh
cd bench
go run . -compress 6 -n 5 /path/to/files/*
```

### zstd

The tables show the median time in milliseconds. The machine is an Intel Xeon Silver 4112 (4 cores, 8 threads) with Linux and Go 1.27.1. The other library is `klauspost/compress` v1.20.3. Other users also loaded the machine, so a time can vary by about 5%.

The files are a 100 MB synthetic application log, a 45 MB tar of Go binaries and a 61 MB tar of Go source. The zstd 1.5.5 command compressed them at levels 1, 3 and 19.

Decoding, 21 runs. The readers read through a 1 MB `bufio.Reader` with 64 KB reads. `DecodeAll` uses one goroutine with any setting, so the table shows the faster of two runs with one and four goroutines. The klauspost `Decoder` has its default concurrency.

| File | Level | klauspost `DecodeAll` | `zstd.Decode` | klauspost `Decoder` | `zstd.Reader` |
|---|---|---|---|---|---|
| Log | 1 | 121.8 | 89.6 | 100.3 | 80.9 |
| Log | 3 | 128.2 | 89.8 | 93.6 | 88.0 |
| Log | 19 | 109.4 | 63.6 | 78.0 | 72.9 |
| Binaries | 1 | 72.2 | 60.5 | 54.6 | 45.9 |
| Binaries | 3 | 80.2 | 57.5 | 61.5 | 54.2 |
| Binaries | 19 | 99.1 | 88.0 | 99.2 | 83.6 |
| Source | 1 | 76.0 | 55.8 | 62.9 | 49.0 |
| Source | 3 | 84.5 | 58.0 | 68.7 | 60.2 |
| Source | 19 | 92.5 | 83.4 | 93.3 | 80.7 |

With `GOMAXPROCS=1`, `zstd.Decode` takes 72 to 126 ms on these files. That is between 3% slower and 14% faster than `DecodeAll`.

Encoding from memory, 9 runs, with the ratio in parentheses. `klauspost/compress` uses `zstd.EncoderLevelFromZstd`: `SpeedFastest` for level 1 and `SpeedDefault` for level 3. `EncodeAll` uses one goroutine.

| File | Level | klauspost `EncodeAll` | `zstd.Encode` | `zstd.Encode`, one CPU |
|---|---|---|---|---|
| Log | 1 | 458.6 (6.110) | 260.9 (6.153) | 373.7 |
| Binaries | 1 | 336.6 (2.704) | 192.6 (2.745) | 269.5 |
| Source | 1 | 308.7 (4.129) | 182.0 (4.341) | 248.9 |
| Log | 3 | 616.8 (5.952) | 442.1 (6.075) | 555.0 |
| Binaries | 3 | 419.5 (2.829) | 337.7 (2.827) | 397.8 |
| Source | 3 | 386.6 (4.655) | 273.1 (4.717) | 347.9 |

Encoding a stream with 64 KB writes, 7 runs. The ratios are the same as above. The `klauspost/compress` `Encoder` has its default concurrency.

| File | Level | klauspost `Encoder` | `zstd.Writer` |
|---|---|---|---|
| Log | 1 | 404.8 | 275.8 |
| Binaries | 1 | 254.2 | 187.4 |
| Source | 1 | 314.8 | 182.3 |
| Log | 3 | 547.2 | 473.7 |
| Binaries | 3 | 339.7 | 315.3 |
| Source | 3 | 358.8 | 306.9 |

The next tables are for arm64. The machine is an Apple M1 Pro with macOS 27 and Go 1.27.3. The files and the setup are the same as above. Other programs also ran on the machine, so a time can vary by about 5%.

Decoding, 21 runs:

| File | Level | klauspost `DecodeAll` | `zstd.Decode` | klauspost `Decoder` | `zstd.Reader` |
|---|---|---|---|---|---|
| Log | 1 | 60.4 | 35.9 | 35.2 | 34.8 |
| Log | 3 | 58.3 | 39.7 | 36.2 | 38.7 |
| Log | 19 | 46.6 | 23.7 | 30.0 | 27.7 |
| Binaries | 1 | 39.1 | 22.1 | 21.6 | 22.3 |
| Binaries | 3 | 40.2 | 25.9 | 25.0 | 25.6 |
| Binaries | 19 | 47.2 | 33.6 | 36.3 | 33.7 |
| Source | 1 | 40.2 | 24.4 | 24.3 | 24.3 |
| Source | 3 | 40.9 | 28.7 | 27.4 | 28.4 |
| Source | 19 | 44.2 | 34.1 | 36.0 | 34.1 |

With `GOMAXPROCS=1`, `zstd.Decode` takes 40 to 62 ms on these files. That is between 0% and 13% slower than `DecodeAll`. `zstd.Reader` takes 41 to 64 ms. That is between 1% and 5% slower than the klauspost `Decoder`. klauspost/compress also decodes the sequences in arm64 assembly.

Encoding from memory, 9 runs, with the ratio in parentheses. The "one CPU" column has 15 runs.

| File | Level | klauspost `EncodeAll` | `zstd.Encode` | `zstd.Encode`, one CPU |
|---|---|---|---|---|
| Log | 1 | 199.3 (6.110) | 121.9 (6.153) | 197.4 |
| Binaries | 1 | 132.9 (2.704) | 77.0 (2.745) | 130.8 |
| Source | 1 | 136.8 (4.129) | 87.3 (4.341) | 139.6 |
| Log | 3 | 241.5 (5.952) | 172.5 (6.075) | 247.1 |
| Binaries | 3 | 157.1 (2.829) | 110.4 (2.827) | 164.2 |
| Source | 3 | 160.3 (4.655) | 115.1 (4.717) | 165.6 |

On one CPU, `zstd.Encode` takes between 1.6% less and 4.5% more time than `EncodeAll`.

To measure your own `.zst` files, run the benchmark tool. It compares the zstd decoders and makes sure that they give the same output. With `-compress` and `-zstd`, it compresses the files at that level and makes sure that both decoders restore them.

```sh
cd bench
go run . -stream -n 9 /path/to/*.zst
go run . -compress 3 -zstd -n 9 /path/to/files/*
```

### Short streams and random data

These tables compare v0.7.4 with v0.7.3. The machine is an Intel Xeon Gold 6128 (6 cores, 12 threads) with Linux and Go 1.27.1, and not the Xeon of the tables above. The log is synthetic, and each stream gets the next piece of it. The values are medians of 15 runs of 30 ms, in a random order. Other programs also ran on the machine. In a second measurement, the medians for klauspost and v0.7.4 changed by up to 23% in the first table and up to 4% in the second. The program that we used for these tables is not in the `bench` module.

The first table shows the time in microseconds for one zstd stream. "New" makes a reader or a writer for each stream and closes it. "Reset" uses one again. Both libraries have their default concurrency. The reads decode streams that `zstd.Writer` wrote at level 3.

| Stream | klauspost v1.20.3, new | klauspost v1.20.3, reset | v0.7.3, new | v0.7.4, new | v0.7.4, reset |
|---|---|---|---|---|---|
| Write 4 KB, level 1 | 233 | 24 | 403 | 32 | 32 |
| Write 4 KB, level 3 | 784 | 36 | 1917 | 93 | 93 |
| Write 64 KB, level 1 | 994 | 318 | 533 | 274 | 258 |
| Write 64 KB, level 3 | 1166 | 455 | 2022 | 462 | 404 |
| Read 4 KB | 835 | 40 | 3204 | 53 | 49 |
| Read 64 KB | 867 | 166 | 3228 | 130 | 135 |

In v0.7.4, a new reader or writer takes about the same time as one that you reset. For 4 KB streams at level 3, a klauspost `Encoder` that you reset is about 2.5 times faster than `zstd.Writer`. If the data is in memory, use `zstd.Encode`, which makes its hash tables for the size of the input.

The second table shows the time in milliseconds for gzip and DEFLATE. For random data, `Deflate` writes into an output buffer that the caller uses again, and the klauspost `Writer` is reset. For the gzip members, the klauspost `Reader` is reset, and the fastcompress columns are `Gunzip`, which allocates its output.

| Data | klauspost v1.20.3 | v0.7.3 | v0.7.4 |
|---|---|---|---|
| Compress 8 MB of random bytes, level 1 | 1.61 | 7.67 | 2.48 |
| Compress 8 MB of random bytes, level 6 | 2.35 | 9.89 | 2.52 |
| Decompress 5,000 members of 100 bytes | 16.9 | 34.3 | 7.3 |
| Decompress 2,000 members of 1,000 bytes | 13.8 | 18.7 | 6.4 |

klauspost is faster for random data. The time for small members depends on their contents, because a dynamic block needs new decode tables. The members in the table have dynamic blocks. In a separate test, 5,000 members of 100 bytes with fixed blocks took 2.1 ms, and klauspost took 3.6 ms.

## Why fastcompress is fast

### Compared with compress/gzip and klauspost/compress

The DEFLATE decoders of `compress/flate` and `klauspost/compress/flate` v1.20.3 have the same design. fastcompress changes the steps that take the most time in the decode loop:

| Step | compress/gzip and klauspost | fastcompress |
|---|---|---|
| Bit buffer | 32 bits | 64 bits |
| Refill | One byte for each turn of a loop | One unaligned 8-byte load, with no branch |
| First table lookup | 9 bits for literals, lengths and distances | 10 bits for literals and lengths, 7 bits for distances |
| Extra bits | A second read after the code | In the table entry, removed with the code in one shift |
| Match copy | `copy` calls into a 32 KB ring buffer | 16 bytes at a time into a flat buffer |
| Decode loop | Go | BMI2 assembly on amd64, Go on other platforms |
| CRC-32 | `hash/crc32`, on the same goroutine | `PMULL` assembly on arm64, and a second goroutine in `Gunzip` above 1 MB |

The flat buffer of `Reader` holds the last 32 KB of output plus up to 1 MB of new output. A match never wraps around the end of the buffer. `Gunzip` decodes directly into the result.

![compress/gzip and klauspost refill a 32-bit buffer one byte at a time. fastcompress refills a 64-bit buffer with one 8-byte load.](docs/why-fast/refill.svg)

![compress/gzip and klauspost shift out the code, then read and shift out the extra bits. fastcompress removes the code and the extra bits with one shift.](docs/why-fast/shift.svg)

![compress/gzip and klauspost copy a match into a ring buffer, and the match can wrap. fastcompress copies 16 bytes at a time into a flat buffer, and the match never wraps.](docs/why-fast/copy.svg)

The images show the same steps. The numbers of bits and bytes are an example.

For compression, `compress/gzip` and `klauspost/compress/gzip` use one goroutine for a stream. `GzipConcurrent` and `Writer.SetConcurrency` split the input into chunks and compress them on more than one goroutine. The output size stays approximately the same as the output of `Gzip`.

The zstd code of klauspost also has BMI2 assembly on amd64 and sequence assembly on arm64. It also decodes the sequences of a block before it executes them. The differences are in smaller details, which [Why zstd is fast](#why-zstd-is-fast) lists, and in goroutines. With more than one CPU, `zstd.Decode` and `zstd.Encode` use more than one goroutine for one frame of 1 MB or more. The klauspost `DecodeAll` and `EncodeAll` use one goroutine.

### How it compresses

- Levels 1-3 find matches with one hash table and no chains. The search checks two positions with one 8-byte load. Over literals, the search step increases.
- Levels 4-6 use a table of 4-byte hashes and a table of 8-byte hashes. The second table keeps two positions for each hash. Levels 5 and 6 try the next position when the match is short.
- Levels 7-9 use hash chains and lazy matching, as zlib does. The hash has 17 bits, and the chains are shorter than in zlib. At level 9, a chain of 1024 gave the same sizes as the zlib chain of 4096.
- Each block holds up to 65535 input bytes. The encoder calculates the size of a stored, a fixed and a dynamic block, and writes the smallest.
- At levels 1-6, the encoder does not search each block of data that does not compress. After a stored block, it samples the bytes of the next block and looks for repeats in it. If the bytes look random and the block has no repeats, it stores the block directly. Random data that repeats only in short parts can become larger than with a full search.
- The Huffman code lengths come from the Moffat and Katajainen method. If a length is more than 15 bits, the encoder uses the package-merge method.
- Concurrent compression gives each goroutine a chunk of 16 blocks. The encoder first puts the 32 KB before the chunk in the hash tables, and ends the chunk with an empty stored block to align it to a byte. Each goroutine also computes the CRC-32 of its chunk. A port of `crc32_combine` from zlib joins the checksums.
- A new stream does not clear the hash tables. The tables keep each position plus a base, and the encoder moves the base past all the old entries and one window more. Each old entry is then too far away, and the distance check of a candidate rejects it. The tables have up to 768 KB, so for an input of 1 KB, the clear took most of the time.

![compress/gzip compresses all chunks on one goroutine. GzipConcurrent compresses each chunk on its own goroutine, and crc32_combine joins the checksums.](docs/why-fast/gzip-concurrent.svg)

### Why decompression is fast

- A 64-bit bit buffer. One unaligned 8-byte load refills it, with no branch.
- Each table entry holds the code length plus the extra bits. One shift removes a code and its extra bits.
- Root tables of 10 and 7 bits, so fewer codes need a second table lookup. If the tables do not fit, the decoder uses 9 and 6 bits.
- The decoder builds each table with the libdeflate method. It writes each code once, and one copy doubles the filled part of the table at each next code length. zlib writes each table entry separately. On the Xeon, the literal/length and distance tables of a block of the log at level 6 take 1.2 µs instead of 3.4 µs.
- `Gunzip`, `Inflate` and `InflateLimit` keep the decoder and its tables in a pool. A new decoder for each gzip member had to clear about 10 KB, and for members of 100 bytes this took most of the time.
- The code lengths in the header of a dynamic block come from 8-byte refills of the bit buffer, not from one byte at a time.
- The table load for the next symbol starts before the refill, so the two delays overlap.
- The decoder reads the next symbol before it copies a match.
- The bit count uses the libdeflate method. The decoder subtracts the full entry and uses only the low 6 bits.
- Match copies move 16 bytes at a time. The first 32 bytes have no loop test, because most matches in log data are 16 bytes or shorter. A short distance repeats as a pattern.
- On amd64 with BMI2, an assembly function does the steps of the fast loop. It keeps all its state in registers. In the compiled Go loop, each shift count must go into CX, and some values come from the stack again in each step. With `GOAMD64=v3` alone, the Go loop was 8-11% faster. The runtime cannot preempt assembly, so one call stops after about 64 KB of output. At the slowest rate that we measured, 2.9 ns for each byte of output, one call takes about 0.2 ms.
- On arm64, an assembly function computes CRC-32 with `PMULL` carry-less multiplies. It folds eight 128-bit lanes in parallel. This is 45 GB/s, and `hash/crc32` is 8.4 GB/s.
- Above 1 MB, `Gunzip` computes the CRC-32 on a second goroutine. The decoder gives it the output in steps of 1 MB or more, because each step can wake the goroutine.
- `Reader` and `InflateReader` decode approximately the quantity of data that a `Read` asks for, but not less than 4 KB. Each subsequent step decodes two times more data, to a maximum of 1 MB. Thus, a program that reads only the start of each stream decodes little more than it reads. When each step decoded up to 1 MB, a read of the first 8,000 bytes of 65,536 streams took 18.5 s on the Xeon. Now `Reader` takes 0.27 s. On the Xeon, `io.ReadAll` of 256 KB streams took 13-26% longer than with 1 MB steps when the heap was 4 MB and a GC cycle ran for each 3 streams. With 64 MB of live heap, the difference was 4%.

![compress/gzip decodes and computes CRC-32 on one goroutine. Above 1 MB, Gunzip computes CRC-32 on a second goroutine while the decoder continues.](docs/why-fast/gunzip-crc.svg)

### Why zstd is fast

- On amd64 with BMI2, assembly decodes the sequences and the four Huffman streams of the literals, executes the sequences, and encodes the sequences. BMI2 shifts take their count from any register. With `GOAMD64=v3` alone, the Go decoder was 15% faster, because the Go loops spent instructions to move shift counts.
- On arm64, assembly decodes, executes and encodes the sequences. On one goroutine, one loop decodes each sequence and then copies it, so that the copies use the time while the decoder waits for its loads. With a loop for each step, a 100 MB log at level 1 took 18% more time on an M1 Pro.
- The decoder decodes the sequences of a block into an array, then executes them. Each of the two loops keeps its state in registers.
- Execution copies 16 bytes at a time. A match closer than 16 bytes starts with one `PSHUFB` that makes the pattern. The loop prefetches the source of the match eight sequences ahead.
- A large frame decodes on two goroutines: one decodes the literals and the sequences, and the other executes them. On arm64, `zstd.Decode` uses three goroutines, as `zstd.Reader` does: one for the literals, one for the sequences, and one that executes them. On an M1 Pro, this made `zstd.Decode` 8% to 37% faster. On a Xeon with hyper-threading, it made a log at level 3 13% slower. With one thread on each core, it made every file faster, so the loss most likely comes from goroutines that share a core. Go does not choose the core of a goroutine, so amd64 keeps two goroutines.
- The history buffer of a `zstd.Reader` grows with the output, and `Close` gives the buffers back to a pool, except for a history buffer larger than approximately 24 MB. Only a frame with a window larger than 8 MB needs such a buffer. A new `Reader` allocated 1.4 MB, and 26 MB for a frame of a `zstd.Writer` at level 3, which does not declare its size. For a stream of a few KB, this took most of the time.
- Each hash table entry of the encoder keeps the first 4 bytes at its position. A candidate that does not match costs no load from the input.
- The fast level checks the last offset two bytes ahead. Both levels encode a match at one of the last three offsets as a repeat offset.
- The encoder chooses the predefined, the previous or a new FSE table by its estimated size.
- The Huffman encoder writes 8 bytes after each 4 symbols, into space that it reserves for the stream. On an M1 Pro, this cut the time to encode the literals of the binaries at level 3 from 32 ms to 8 ms.
- A large input compresses on two goroutines: one finds the matches, and the other encodes them. The encoder keeps the block buffers of the two goroutines from one call to the next. New buffers for each call took 2.5 ms, more than the second goroutine saved for a 1 MB input.
- `Encode` knows the size of its input, and it makes the hash tables no larger than the next power of two above that size, but not smaller than 1,024 entries. A new frame fills every table entry, 1.25 MB at level 3, and for an input of a few KB the fill took most of the time. On the Xeon, 4 KB inputs take 54-62% less time at level 3 and 19% less at level 1, and the output grows by less than 0.1% of the input. A `Writer` does not know the size and uses the full tables.
- The input buffer of a `zstd.Writer` grows with the input, and `Close` gives the buffers and the tables back to a pool. A new `Writer` allocated 18 MB at level 3, and for a stream of a few KB this took most of the time. The output does not change.

![klauspost DecodeAll decodes and executes each block on one goroutine. zstd.Decode uses two goroutines on amd64 and three on arm64, so the next block decodes while the current block executes.](docs/why-fast/zstd-pipeline.svg)

## Safety

The fast decode loop uses `unsafe` pointers, or assembly on amd64, and has no bounds checks. These limits keep each access in its buffer:

- The loop stops when fewer than 25 input bytes or 323 output bytes remain.
- Each table index has a mask with the table size.
- The decoder compares each match distance with the output that it wrote.

The match search of the compressor also loads input through `unsafe` pointers:

- An 8-byte load is at a position that is at least 8 bytes before the end of the block.
- A load at a match candidate occurs only if the candidate is at or after 0 and before the current position.

The token writer stores 8 bytes at a time through an `unsafe` pointer. Before each block, it reserves the bytes for the bits that the symbol counts of the block give, plus 16 bytes. The tests recount the symbols of each block from its tokens, and they stop if the counts are different.

The tests compare the decoder output with `compress/flate` and `compress/gzip` on random and fuzz input. They decode the compressor output with `compress/flate`, `compress/gzip` and fastcompress. The tests run with `-race` and with `-gcflags=all=-d=checkptr`. These checks do not see into assembly. Other tests and a fuzz test make sure that the assembly loop and the Go loop decode the same data and refuse the same data. On Linux, a test puts the input and the output of the decoder next to pages that the process cannot access. An access past the end of a buffer then stops the test. The CI also runs the Go loop with `-tags purego`. It runs the decoder and the compressor tests on linux/amd64, linux/arm64 and darwin/arm64.

The zstd decoder also uses `unsafe` pointers and assembly without bounds checks. These limits keep each access in its buffer:

- Each table index has a mask with the table size.
- Before the decoder copies a sequence, it compares the sequence with the literals that remain and with the end of the block. It compares each offset with the output of the frame and with the window.
- The output has 32 spare bytes after each block, and the literals have 32 spare bytes after their end.
- The assembly loops stop 24 bytes before the start of a bitstream. The Go code decodes the rest.

The zstd encoder writes through `unsafe` pointers into space that it reserves first. Each table index has a mask, and each position stays 8 bytes before the end of the input.

The zstd tests decode files from the zstd 1.5.5 command and compare them with the output of that command. In the `bench` module, the tests compare the decoder with `klauspost/compress` on fuzz input, and make sure that fastcompress does not accept input that `klauspost/compress` refuses. The fastcompress and `klauspost/compress` decoders must restore the encoder output. We also decoded the encoder output with the zstd command. Other tests make sure that the assembly and the Go code give the same output and refuse the same data. The input of these tests is files, encoder output, damaged copies, fuzz input, random sequences, and random bitstreams from random tables. The tests of the executor also make sure that it writes nothing past the space of the output. The CI also runs the Go code with `-tags purego`.

## Tests

```sh
go test ./...
go test -run '^$' -fuzz FuzzReader -fuzztime 60s ./gzip
go test -run '^$' -fuzz FuzzWriter -fuzztime 60s ./gzip
```

To compare a directory of `.gz` files with `compress/gzip`, set `FASTCOMPRESS_CORPUS`:

```sh
FASTCOMPRESS_CORPUS=/path/to/gz-files go test ./gzip
```

To profile one file, set `FASTCOMPRESS_BENCH` and run `BenchmarkReader`, `BenchmarkReaderCopy` or `BenchmarkGunzip` in `./gzip`. To profile compression of one uncompressed file, set `FASTCOMPRESS_RAW` and run `BenchmarkGzip`.

For zstd:

```sh
go test -run '^$' -fuzz FuzzDecode -fuzztime 60s ./zstd
go test -run '^$' -fuzz FuzzReader -fuzztime 60s ./zstd
go test -run '^$' -fuzz FuzzRoundTrip -fuzztime 60s ./zstd
go test -run '^$' -fuzz FuzzWriter -fuzztime 60s ./zstd
cd bench && go test .
```

`FASTCOMPRESS_ZSTD_CORPUS` names a directory of `.zst` files to decode. If a file with the same name without `.zst` exists, the test compares the output with it. `FASTCOMPRESS_ZSTD_BENCH` names one `.zst` file for `BenchmarkDecode` and `BenchmarkReader` in `./zstd`. `FASTCOMPRESS_ZSTD_ENC_BENCH` names one file for `BenchmarkEncode`, at the level in `FASTCOMPRESS_ZSTD_LEVEL`.

## License

MIT. The table builder in `gzip/tables.go` follows libdeflate. The tests compare it with a port of the zlib 1.2.12 table builder. The CRC-32 combination in `gzip/crc32_combine.go` is a port of zlib. Parts of the zstd code follow Go's `internal/zstd` and the zstd library. [NOTICE](NOTICE) has their licenses.
