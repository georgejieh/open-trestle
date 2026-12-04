require "sinatra"

get "/" do
  "Hello"
end

post "/items/:id" do |id|
  id
end

get "/hello/#{name}" do
  "hi"
end
