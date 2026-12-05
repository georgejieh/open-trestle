require "thor"

class App < Thor
  desc "hello NAME", "say hello to NAME"
  def hello(name)
    puts "Hello #{name}"
  end

  desc LIST_USAGE, "list items"
  def list
  end
end
