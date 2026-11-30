require_relative "greet/text"

module Greet
  PREFIX = "Hello, "

  def self.greet(name)
    PREFIX + Text.clean(name)
  end

  def self.farewell(name)
    "Goodbye, " + Text.clean(name)
  end
end
