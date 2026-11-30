require_relative "../lib/report"

report = Report.new("Daily totals", [["orders", 12], ["refunds", 1]])
if ARGV.first == "--xml"
  puts report.to_xml
else
  puts report.to_html
end
