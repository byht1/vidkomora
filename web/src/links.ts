/** Finds links in pasted text: one or more in a line, with or without words around them. */
export function findLinks(text: string): { links: string[]; wrong: string[] } {
  const links = new Set<string>();
  const wrong: string[] = [];
  for (const line of text.split(/\r?\n/)) {
    if (!line.trim()) continue;
    const found = (line.match(/https?:\/\/\S+/gi) ?? [])
      .flatMap((x) => x.split(/[,;](?=https?:\/\/)/i))
      .map((x) => x.replace(/[,;]+$/, ""))
      .filter((x) => URL.canParse(x));
    if (!found.length) wrong.push(line.trim());
    for (const x of found) links.add(x);
  }
  return { links: [...links], wrong };
}
