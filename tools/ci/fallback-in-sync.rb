#!/usr/bin/env ruby
# Fails if the macOS fallback job's steps, minus its guard step, differ
# from the macos job's steps in .github/workflows/ci.yml, so the two can't
# drift apart.
require "yaml"

path = ARGV[0] || ".github/workflows/ci.yml"
jobs = YAML.load_file(path)["jobs"]
primary = jobs.fetch("macos")["steps"]
fallback = jobs.fetch("macos-fallback")["steps"].reject do |s|
  s["name"] == "Check that the macos-latest job never started"
end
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
