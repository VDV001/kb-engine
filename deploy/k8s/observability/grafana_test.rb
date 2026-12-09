require "yaml"
require "json"

path = ARGV.fetch(0, File.join(__dir__, "grafana.yaml"))
document = YAML.load_stream(File.read(path)).find do |entry|
  entry.dig("metadata", "name") == "grafana-dashboard-kbengine"
end
dashboard = JSON.parse(document.fetch("data").fetch("kbengine.json"))
panel = dashboard.fetch("panels").find { |entry| entry.fetch("title") == "Ошибки в секунду" }
target = panel.fetch("targets").fetch(0)
query = target.fetch("expr")
match = /\Asum by \(route, code\) \(rate\(kbengine_http_requests_total\{code(!~|=~)"([^"]+)"\}\[1m\]\)\)\z/.match(query)
abort "Unexpected RED query or grouping" unless match && target.fetch("legendFormat") == "{{route}} {{code}}"
operator, pattern = match.captures
matcher = Regexp.new("\\A(?:#{pattern})\\z")
series = [
  ["/api/entries", "200"], ["/api/entries", "302"], ["/api/entries", "304"],
  ["/api/entries", "404"], ["/api/stats", "404"], ["/api/stats", "500"]
]
observed = series.select { |_, code| matcher.match?(code) == (operator == "=~") }
expected = [["/api/entries", "404"], ["/api/stats", "404"], ["/api/stats", "500"]]
abort "Expected only #{expected.inspect}, got #{observed.inspect}" unless observed == expected
puts "ConfigMap and dashboard valid; selected #{observed.inspect}"
