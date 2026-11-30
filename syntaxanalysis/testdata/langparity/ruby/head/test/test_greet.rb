require "minitest/autorun"
require_relative "../lib/greet"

class GreetTest < Minitest::Test
  def test_greet
    assert_equal "Hello, Ada", Greet.greet("Ada", excited: false)
  end
end
