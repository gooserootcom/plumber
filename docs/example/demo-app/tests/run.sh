#!/usr/bin/env bash
# Runs the unit tests and writes a JUnit report that Plumber picks up (tests: in goose.yml).
. src/calc.sh
mkdir -p reports
pass=0; cases=""
check() { # name expected actual
  if [ "$2" = "$3" ]; then pass=$((pass+1)); cases="$cases<testcase name=\"$1\"/>"; echo "  ok   $1";
  else cases="$cases<testcase name=\"$1\"><failure>expected $2, got $3</failure></testcase>"; echo "  FAIL $1"; fi
}
check "add 2+3"  5  "$(add 2 3)"
check "add -1+1" 0  "$(add -1 1)"
check "mul 4*5"  20 "$(mul 4 5)"
echo "<testsuite name=\"calc-${SUITE:-unit}\">$cases</testsuite>" > "reports/junit-${SUITE:-unit}.xml"
[ "$pass" -eq 3 ]
