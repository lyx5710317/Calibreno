// XHTML boundaries shared by the offline pronunciation plugins.
export const protectedTags = new Set("ruby rt rp rtc nav script style textarea pre code kbd samp svg math audio video iframe".split(" "));
export const voidTags = new Set("area base br col embed hr img input link meta param source track wbr".split(" "));
export const blockTags = new Set("address article aside blockquote br center dd div dl dt figcaption figure footer h1 h2 h3 h4 h5 h6 header hr li main ol p section table td th tr ul".split(" "));
