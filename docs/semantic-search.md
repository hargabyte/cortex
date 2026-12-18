# Semantic Search

Run `cx scan --embed` to enable local semantic search. An ordinary scan works without a model.

## Usage

```bash
cx scan --embed
# Find related code by meaning
cx find --semantic "validate user credentials"    # Finds: LoginUser, AuthMiddleware, CheckPassword
cx find --semantic "database connection pooling"  # Finds: NewPool, GetConn, releaseConn
cx find --semantic "error handling for HTTP"      # Finds: HandleError, WriteErrorResponse

# Hybrid search combines multiple signals
cx context --smart "add rate limiting" --budget 8000
# Uses: 50% semantic similarity + 30% keyword match + 20% PageRank importance
```

## How It Works

1. During `cx scan --embed`, entity signatures and doc comments are embedded using all-MiniLM-L6-v2
2. Embeddings are stored in Dolt with full version history
3. Queries are embedded and compared using cosine similarity
4. Results are ranked by conceptual relevance, not just string matching

## Requirements

First use downloads the pinned [MiniLM model](https://huggingface.co/sentence-transformers/all-MiniLM-L6-v2/tree/1110a243fdf4706b3f48f1d95db1a4f5529b4d41) and tokenizer, about 91 MB. Cortex checks downloads against SHA-256 and reuses the local files offline. Set `CX_MODEL_DIR` to override `~/.cx/models`. To preload an offline machine, copy the `sentence-transformers_all-MiniLM-L6-v2` folder into that directory. Hugot runs inference locally.

When a signature or doc comment changes, a scan drops the old vector. Use `cx scan --incremental --embed` to refresh missing vectors. Archived symbols do not participate in current searches.

Successful scans commit vectors alongside symbols, so a scan tag also captures the embeddings. If inference fails, Cortex still commits the graph and exits with an error. A requested tag is skipped until a successful scan.

## Search Types

| Type | Command | Use When |
|------|---------|----------|
| **Name search** | `cx find Login` | You know the entity name |
| **Full-text** | `cx find "authentication JWT"` | Searching by keywords |
| **Semantic** | `cx find --semantic "validate credentials"` | Searching by concept/meaning |
| **Hybrid** | `cx context --smart "task"` | Getting task-relevant context |

## Tips

- Semantic search finds conceptually related code even when keywords differ
- Combine with `--type` and `--lang` filters for precision
- Use 2-4 focused keywords for best results with `--smart`
