#!/usr/bin/env bash
set -eu
goversion=$1 hash=$2 day=$3 week=$4 save=$5
family="go-build-v2-$RUNNER_OS-$RUNNER_ARCH-$goversion-$BUILD_FAMILY-"
generation=$family
case "$BUILD_FAMILY" in
  plain|cover|race|race-ui|dist|lint) generation="$family$week-" ;;
esac
scope="$generation$BUILD_SCOPE-"

# A new daily key alone keeps inheriting every old object. Once per ISO
# week, let the first writer rebuild instead. Readers can still use last
# week's archive while waiting for a successful upload, but never resave it.
echo "build_key=$scope$hash-$day"
echo 'build_restore_keys<<END'
echo "$scope$hash-"
echo "$scope"
echo "$generation"
if [[ "$save" == false && "$generation" != "$family" ]]; then
  echo "$family"
fi
echo 'END'
