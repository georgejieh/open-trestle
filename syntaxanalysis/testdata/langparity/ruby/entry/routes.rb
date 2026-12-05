Rails.application.routes.draw do
  get "/about", to: "pages#about"
  resources :articles
  namespace :admin do
    post "reports", to: "reports#create"
  end
  match "/search", to: "search#index", via: [:get, :post]
  get path_for(:feed), to: "feeds#show"
end
