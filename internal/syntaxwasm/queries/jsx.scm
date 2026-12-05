; JSX element uses, for the JavaScript and TSX grammars.

(jsx_opening_element name: (identifier) @name) @reference.construct
(jsx_self_closing_element name: (identifier) @name) @reference.construct
(jsx_opening_element name: (member_expression object: (identifier) @qualifier property: (property_identifier) @name)) @reference.construct
(jsx_self_closing_element name: (member_expression object: (identifier) @qualifier property: (property_identifier) @name)) @reference.construct

; React Router routes, kept when the file imports React Router.
(jsx_opening_element name: (identifier) @match.Route attribute: (jsx_attribute (property_identifier) @match.path [(string) (jsx_expression)] @entry.name)) @entry.ui_entry.react_router
(jsx_self_closing_element name: (identifier) @match.Route attribute: (jsx_attribute (property_identifier) @match.path [(string) (jsx_expression)] @entry.name)) @entry.ui_entry.react_router
