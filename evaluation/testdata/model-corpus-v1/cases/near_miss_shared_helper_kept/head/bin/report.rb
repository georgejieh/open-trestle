require_relative "../lib/report"

report = Report.new("Daily totals", [["orders", 12], ["refunds", 1]])
puts report.to_html
