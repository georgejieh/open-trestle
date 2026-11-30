require_relative "greet/text"

module Greet
  PREFIX = "Hello, "

  def self.greet(name, excited: false)
    PREFIX + Text.clean(name) + (excited ? "!" : "")
  end

  def self.shout(name)
    Text.clean(name).upcase
  end
end
