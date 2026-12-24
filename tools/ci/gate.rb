#!/usr/bin/env ruby
# The one check branch protection requires, ci-gate. Reads the results of
# every job of the run, as toJSON(needs) gives them, from the NEEDS
# environment variable (or a file named first), and passes only when:
#
# - the changes job succeeded;
# - for a diff of docs only, every other job succeeded or was skipped;
# - otherwise every job succeeded, except that the macOS job may be
#   replaced: when macos-latest never got a runner (the macos-gate job's
#   run output is true), the Intel fallback must have succeeded instead.
require "json"

MAC = %w[macos macos-gate macos-fallback].freeze

# Returns the reasons the run fails the gate; none when it passes.
def gate_failures(needs)
  result = ->(job) { needs.dig(job, "result") || "missing" }
  changes = needs["changes"]
  return ["changes: #{result.("changes")}"] unless changes && changes["result"] == "success"
  code = changes.dig("outputs", "code") == "true"
  others = needs.keys - ["changes"]
  unless code
    return others.reject { |j| %w[success skipped].include?(result.(j)) }.map { |j| "#{j}: #{result.(j)}" }
  end
  failures = (others - MAC).reject { |j| result.(j) == "success" }.map { |j| "#{j}: #{result.(j)}" }
  failures << "macos-gate: #{result.("macos-gate")}" unless result.("macos-gate") == "success"
  unless result.("macos") == "success"
    replaced = needs.dig("macos-gate", "outputs", "run") == "true" && result.("macos-fallback") == "success"
    unless replaced
      failures << "macos: #{result.("macos")}, and the fallback didn't replace it (macos-gate run: " \
                  "#{needs.dig("macos-gate", "outputs", "run").inspect}, macos-fallback: #{result.("macos-fallback")})"
    end
  end
  failures
end

if $PROGRAM_NAME == __FILE__
  text = ARGV[0] ? File.read(ARGV[0]) : ENV.fetch("NEEDS")
  failures = gate_failures(JSON.parse(text))
  if failures.empty?
    puts "ci-gate: every job passed"
    exit 0
  end
  warn "ci-gate: failing:"
  failures.each { |f| warn "  #{f}" }
  exit 1
end
