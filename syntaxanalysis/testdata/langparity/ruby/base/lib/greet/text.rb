module Greet
  module Text
    def self.clean(value)
      trimmed = value.strip
      if trimmed.empty?
        return "guest"
      end
      trimmed
    end
  end
end
