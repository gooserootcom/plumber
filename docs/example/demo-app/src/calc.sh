#!/usr/bin/env bash
# A tiny "application" for the Plumber walkthrough: a calculator in shell.
add() { echo $(( $1 + $2 )); }
mul() { echo $(( $1 * $2 )); }
