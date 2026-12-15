# Renderers

A renderer optionally adapts an entry's text for display. Renderers are built into the web page for now; data sources never reference them. The core stores neutral facts.

Each renderer declares source glob patterns and optionally kinds. The picker chooses a matching exact source before a glob, then the longest matching glob; a kind constraint breaks a tie. With no match, Markdown is rendered by default, with raw HTML disabled. Plain-text renderers preserve line breaks and link addresses, and some also display emoji.

External renderers are a later step: an executable would read one entry as JSON on stdin and write HTML on stdout, cached by the server. They are not loaded or run today.
