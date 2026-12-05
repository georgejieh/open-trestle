<?php

use Illuminate\Support\Facades\Route;

Route::get('/users/{id}', [UserController::class, 'show']);
Route::post('/users', [UserController::class, 'store']);
Route::resource('photos', PhotoController::class);
Route::get("/reports/$year", [ReportController::class, 'index']);
Route::middleware('auth')->group(function () {
    Route::put('/profile', [ProfileController::class, 'update']);
});
