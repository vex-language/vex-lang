#!/usr/bin/env ruby
# Fails if the macOS fallback job's steps, after its superseded check,
# differ from the macos job's steps in .github/workflows/ci.yml, so the two
# can't drift apart.
require "yaml"

path = ARGV[0] || ".github/workflows/ci.yml"
jobs = YAML.load_file(path)["jobs"]
primary = jobs.fetch("macos")["steps"]
fallback = jobs.fetch("macos-fallback")["steps"]
# The fallback's own leading steps, up to the superseded check, run only
# there.
cut = fallback.index { |step| step["id"] == "superseded" }
fallback = fallback.drop(cut + 1) if cut
if primary == fallback
  puts "macos-fallback runs the same #{primary.length} steps as macos"
  exit 0
end
warn "macos-fallback's steps differ from the macos job's; change both together"
[primary.length, fallback.length].max.times do |i|
  next if primary[i] == fallback[i]
  warn "  step #{i + 1}: macos #{primary[i].inspect}"
  warn "          fallback #{fallback[i].inspect}"
end
exit 1
