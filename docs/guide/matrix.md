---
title: Matrix builds
section: pipelines
order: 50
summary: Fan a job out into one copy per combination of values.
---

```yaml
jobs:
  test:
    matrix:
      node: ["20", "22"]
      os: [alpine, bookworm]
    image: node:${{ matrix.node }}-${{ matrix.os }}
    steps: [npm ci, npm test]
```

This creates four jobs, `test (node=20, os=alpine)`, `test (node=20, os=bookworm)` and so on,
which run in parallel on any agents with capacity.

## Reading matrix values

- In expressions: `${{ matrix.node }}`
- In steps, as environment variables: `$MATRIX_NODE`, `$MATRIX_OS`

## Dependencies on a matrix job

A job that `needs: test` waits for **every** copy. `needs.test.status` is `success` only when all
copies succeeded (copies with `allow_failure` don't count), and `needs.test.outputs` merges the
outputs of all copies.

## Tips

- Quote numbers that look like versions (`"20"`, `"3.10"`) so YAML doesn't turn `3.10` into `3.1`.
- Combine with `if:` per step to vary behaviour: `if: matrix.os == 'alpine'`.
- To split a long test suite across copies, give the matrix a shard index and pass it to your
  test runner: `matrix: { shard: ["1", "2", "3"] }` then `npm test -- --shard=$MATRIX_SHARD/3`.
- To run variants side by side *inside one job* (one checkout, one install), use
  [parallel steps](/docs/parallel-steps) instead.
