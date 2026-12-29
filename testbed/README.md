# flakelab testbed

A fast pytest suite (~44 tests) with intentionally planted flakes for verifying
each stage of `flakelab`:

- **Single polluter (env leak):** `test_env_leak.py::test_polluter_sets_env` -> `test_env_leak.py::test_victim_env_clean`
- **Two-test polluter pair:** `test_pair_leak.py::test_pair_arm` + `test_pair_leak.py::test_pair_trigger` -> `test_pair_leak.py::test_victim_pair_clean`
- **CPU-starvation timing flake:** `test_cpu_flake.py::test_cpu_starvation_timing`
- **External network dependency:** `test_network_flake.py::test_external_network_call`
- **Localhost-only control (must NOT be flagged):** `test_network_flake.py::test_localhost_control`
- **Purely random unexplained failure:** `test_random_flake.py::test_purely_random_failure`
- **36 fast dummy filler tests:** `test_dummy_filler.py::test_dummy_pass[0..35]`

## Build the Docker image (from repo root)

```sh
docker build -f testbed/Dockerfile -t flakelab-testbed .
```

## Example runs

```sh
# Local order-dependent check
flakelab run test_env_leak.py::test_victim_env_clean --workdir testbed --budget 30

# Docker CPU / network isolation check
flakelab run test_cpu_flake.py::test_cpu_starvation_timing --workdir testbed --sandbox docker --image flakelab-testbed --cpus 0.25 --markdown
```
