<?php

namespace App\Controller;

use Symfony\Component\Console\Attribute\AsCommand;
use Symfony\Component\Routing\Attribute\Route;

class BlogController
{
    #[Route('/blog', name: 'blog_list')]
    public function list(): string
    {
        return 'list';
    }

    #[Route(path: '/blog/{slug}', methods: ['GET'])]
    public function show(string $slug): string
    {
        return $slug;
    }
}

#[AsCommand(name: 'app:create-user', description: 'Creates a user')]
class CreateUserCommand
{
}
