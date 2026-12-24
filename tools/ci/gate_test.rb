#!/usr/bin/env ruby
# Checks tools/ci/gate.rb on runs it must pass and runs it must fail.
require_relative "gate"

def run(code:, macos: "success", gate: "success", gate_run: "", fallback: "skipped", others: {})
  needs = {
    "changes" => { "result" => "success", "outputs" => { "code" => code.to_s } },
    "test" => { "result" => code ? "success" : "skipped" },
    "windows" => { "result" => code ? "success" : "skipped" },
    "macos" => { "result" => macos },
    "macos-gate" => { "result" => gate, "outputs" => { "run" => gate_run } },
    "macos-fallback" => { "result" => fallback },
  }
  others.each { |k, v| needs[k] = { "result" => v } }
  needs
end

CASES = [
  ["docs only, everything skipped", run(code: false, macos: "skipped", gate: "skipped"), true],
  ["code, all green", run(code: true), true],
  ["code, macos not acquired, fallback green", run(code: true, macos: "cancelled", gate_run: "true", fallback: "success"), true],
  ["code, a job failed", run(code: true, others: { "fuzz" => "failure" }), false],
  ["code, a job skipped", run(code: true, others: { "fuzz" => "skipped" }), false],
  ["code, a job cancelled", run(code: true, others: { "fuzz" => "cancelled" }), false],
  ["code, macos failed after starting", run(code: true, macos: "failure", gate_run: ""), false],
  ["code, macos not acquired, fallback failed", run(code: true, macos: "cancelled", gate_run: "true", fallback: "failure"), false],
  ["code, macos not acquired, fallback skipped", run(code: true, macos: "cancelled", gate_run: "true", fallback: "skipped"), false],
  ["code, macos-gate failed", run(code: true, gate: "failure"), false],
  ["code, macos timed out (cancelled after starting)", run(code: true, macos: "cancelled", gate_run: ""), false],
  ["docs only, a job failed anyway", run(code: false, macos: "skipped", gate: "skipped", others: { "vscode" => "failure" }), false],
  ["changes failed", run(code: true).merge("changes" => { "result" => "failure" }), false],
  ["changes missing", run(code: true).reject { |k, _| k == "changes" }, false],
].freeze

failed = 0

# ci-gate must need every other job of ci.yml, or a failing job could
# merge unseen.
require "yaml"
jobs = YAML.load_file(File.expand_path("../../.github/workflows/ci.yml", __dir__))["jobs"]
missing = jobs.keys - ["ci-gate"] - Array(jobs.dig("ci-gate", "needs"))
unless missing.empty?
  failed += 1
  puts "FAIL: ci-gate doesn't need #{missing.join(", ")}"
end

CASES.each do |name, needs, want|
  got = gate_failures(needs).empty?
  next if got == want
  failed += 1
  puts "FAIL: #{name}: passed=#{got}, want #{want}: #{gate_failures(needs).inspect}"
end
puts(failed.zero? ? "gate.rb: all #{CASES.size} cases pass, and ci-gate needs every job" : "gate.rb: #{failed} failure(s)")
exit(failed.zero? ? 0 : 1)
