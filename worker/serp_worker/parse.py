"""Parse a Google results page with selectolax.

Google's class names are obfuscated and change, so the parser anchors on structure and
attributes (h3 inside a link, data-hveid containers, data-q, /search? links) with
fallback chains.
"""

from urllib.parse import parse_qs, urljoin, urlparse

from selectolax.lexbor import LexborHTMLParser as HTMLParser
from selectolax.lexbor import LexborNode as Node

GOOGLE = "https://www.google.com"

EMPTY_MARKERS = ("did not match any documents", "no results found for")


def _text(node: Node | None) -> str:
    return " ".join(node.text(separator=" ").split()) if node else ""


def _ancestor(node: Node, pred) -> Node | None:
    cur = node.parent
    while cur is not None:
        if pred(cur):
            return cur
        cur = cur.parent
    return None


def _inside(node: Node, *ids: str) -> bool:
    return _ancestor(node, lambda n: n.attributes.get("id") in ids) is not None


def resolve_link(href: str) -> tuple[str, str]:
    """Return (link, link_source). /goto?url= and /url?q= carry the target in the query.

    Google may put an encoded token there instead of the address. Such a link still leads to the
    site, but only through Google, so it is kept as a full Google address ("goto_encoded").
    """
    if href.startswith(("http://", "https://")):
        return href, "direct"
    u = urlparse(href)
    if u.path in ("/goto", "/url"):
        qs = parse_qs(u.query)
        target = (qs.get("url") or qs.get("q") or [""])[0]
        if target.startswith(("http://", "https://")):
            return target, "goto_decoded"
        if target and not target.startswith("/"):
            return urljoin(GOOGLE, href), "goto_encoded"
    return href, "unresolved"


def parse_organic(tree: HTMLParser) -> list[dict]:
    results, seen = [], set()
    root = tree.css_first("#rso") or tree.css_first("#search") or tree.body
    if root is None:
        return results
    for h3 in root.css("h3"):
        if _inside(h3, "tads", "tadsb"):
            continue
        a = _ancestor(h3, lambda n: n.tag == "a" and "href" in n.attributes)
        if a is None:
            continue
        link, source = resolve_link(a.attributes.get("href") or "")
        if source == "unresolved" or link in seen:
            continue
        seen.add(link)
        block = _ancestor(h3, lambda n: "data-hveid" in n.attributes) or a.parent
        snippet_node = None
        if block is not None:
            snippet_node = (
                block.css_first("[data-sncf]")
                or block.css_first('div[style*="line-clamp"]')
                or block.css_first(".VwiC3b")
            )
        cite = (block.css_first("cite") if block is not None else None) or a.css_first("cite")
        results.append(
            {
                "position": len(results) + 1,
                "title": _text(h3),
                "link": link,
                "displayed_link": _text(cite),
                "link_source": source,
                "snippet": _text(snippet_node),
            }
        )
    return results


def parse_ads(tree: HTMLParser) -> list[dict]:
    ads = []
    for block in tree.css("#tads [data-text-ad], #tadsb [data-text-ad]"):
        a = block.css_first("a[href]")
        heading = block.css_first('[role="heading"]') or block.css_first("h3")
        if a is None or heading is None:
            continue
        display = block.css_first(".x2VHCd") or block.css_first("cite")
        desc = block.css_first(".MUxGbd") or block.css_first("[data-content-feature]")
        ads.append(
            {
                "position": len(ads) + 1,
                "title": _text(heading),
                "link": a.attributes.get("href") or "",
                "displayed_link": _text(display),
                "description": _text(desc),
            }
        )
    return ads


def parse_related_questions(tree: HTMLParser) -> list[dict]:
    out, seen = [], set()
    for node in tree.css("[data-q], .related-question-pair, [data-initq]"):
        q = node.attributes.get("data-q") or node.attributes.get("data-initq") or _text(node)
        q = (q or "").strip()
        if q and q not in seen:
            seen.add(q)
            out.append({"question": q})
    return out


def parse_related_searches(tree: HTMLParser) -> list[dict]:
    out, seen = [], set()
    for a in tree.css("#botstuff a[href], #bres a[href]"):
        href = a.attributes.get("href") or ""
        if not href.startswith("/search?"):
            continue
        q = (parse_qs(urlparse(href).query).get("q") or [""])[0] or _text(a)
        if q and q not in seen:
            seen.add(q)
            out.append({"query": q, "link": href})
    return out


def parse_serp(body: str) -> dict:
    tree = HTMLParser(body)
    return {
        "organic_results": parse_organic(tree),
        "ads": parse_ads(tree),
        "related_questions": parse_related_questions(tree),
        "related_searches": parse_related_searches(tree),
    }


def is_empty_serp(body: str) -> bool:
    low = body.lower()
    return any(m in low for m in EMPTY_MARKERS)
