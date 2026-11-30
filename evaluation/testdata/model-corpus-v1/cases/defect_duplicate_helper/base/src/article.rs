use crate::text::slugify;

pub struct Article {
    pub title: String,
    pub body: String,
}

impl Article {
    /// Returns the file name the article is published under.
    pub fn file_name(&self) -> String {
        format!("{}.html", slugify(&self.title))
    }
}
