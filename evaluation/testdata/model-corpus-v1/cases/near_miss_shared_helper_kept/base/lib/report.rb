# Renders a titled table of name and value rows.
class Report
  def initialize(title, rows)
    @title = title
    @rows = rows
  end

  def to_xml
    items = @rows.map { |name, value| "<row name=\"#{escape(name)}\">#{escape(value)}</row>" }
    "<report title=\"#{escape(@title)}\">#{items.join}</report>"
  end

  def to_html
    items = @rows.map { |name, value| "<tr><td>#{escape(name)}</td><td>#{escape(value)}</td></tr>" }
    "<h1>#{escape(@title)}</h1><table>#{items.join}</table>"
  end

  private

  def escape(text)
    text.to_s.gsub("&", "&amp;").gsub("<", "&lt;").gsub(">", "&gt;").gsub("\"", "&quot;")
  end
end
