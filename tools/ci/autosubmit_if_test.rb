# Checks which pull_request_target events start autosubmit.yml's job, by
# evaluating the job's `if:` expression on made-up events. The expression
# uses only ==, ||, &&, parentheses, contains and fromJSON, which are
# translated to Ruby here; anything else fails the test, so a new kind of
# expression gets a matching evaluator rather than a silent pass.
require "json"
require "yaml"

workflow = YAML.load_file(File.join(__dir__, "../../.github/workflows/autosubmit.yml"))
expr = workflow.fetch("jobs").fetch("autosubmit").fetch("if")

def evaluate(expr, action, label)
  ruby = expr.gsub(/fromJSON\('([^']*)'\)/) { JSON.parse(Regexp.last_match(1)).inspect }
  ruby = ruby.gsub(/contains\(/, "__contains(")
  ruby = ruby.gsub("github.event.action", action.inspect)
  ruby = ruby.gsub("github.event.label.name", label.to_s.inspect)
  rest = ruby.gsub(/"(?:[^"\\]|\\.)*"|'[^']*'/, "").gsub(/__contains|==|\|\||&&|[()\[\],\s]/, "")
  raise "unsupported expression: #{expr}" unless rest.empty?
  __contains = ->(list, item) { list.include?(item) }
  eval(ruby.gsub("__contains(", "__contains.call(").gsub("'", '"'))
end

cases = [
  # action, label (nil when the event has none), runs?
  ["synchronize", nil, true],
  ["reopened", nil, true],
  ["labeled", "autosubmit", true],
  ["labeled", "audit ok", true],
  ["labeled", "do not merge", true],
  ["unlabeled", "autosubmit", true],
  ["unlabeled", "audit ok", true],
  ["unlabeled", "do not merge", true],
  ["labeled", "needs audit", false],
  ["unlabeled", "needs audit", false],
  ["labeled", "bug", false],
  ["labeled", "audit", false],
]
failed = false
cases.each do |action, label, want|
  got = evaluate(expr, action, label)
  next if got == want
  puts "FAIL: #{action} #{label.inspect}: job runs #{got}, want #{want}"
  failed = true
end
puts "autosubmit.yml if: all cases pass" unless failed
exit(failed ? 1 : 0)
