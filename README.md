# pit

`pit` is the command-line tool for pitcrew-ci. It speeds up CI jobs and records telemetry as OpenTelemetry Protocol (OTLP) data.

## Usage

Run `pit version` to print the installed version.

## Results Folder

`pit` writes OTLP records to `results.otlp.jsonl` inside the results folder. It selects the folder in this order:

1. `$PIT_DIR`
2. `$RUNNER_TEMP/pitcrew`
3. `$XDG_STATE_HOME/pitcrew`
4. `~/.local/state/pitcrew`

## Build

```sh
CGO_ENABLED=0 go build -o build/pit ./cmd/pit
```

## Credits

- `libnosync` builds on ideas from `libeatmydata` by Stewart Smith.
- Telemetry schemas and wire formats use OpenTelemetry and OpenTelemetry Weaver.

## License

Apache-2.0. See `LICENSE`.
