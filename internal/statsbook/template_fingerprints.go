package statsbook

// The official US Letter and A4 workbooks share an export layout despite their different cover dates.
const wftdaLayout = "04ee4387a355fe2623f5b4899c5cdcb6eed576e6f79bef99eab11b2272e55b3a"

var wftdaBlankSheets = map[string][]string{
	"Colophon":                  {"100a74df3ad42f50dfbb56b93c47b61db4e7481a2031619f9de60721028d8841"},
	"Credits":                   {"108358acaf37894b9ce3265089b460aec5095eb7f53d844e99ec1f493b73aef9", "11111a5133f2acc8149ae8b699d8e1baddec2fba302a8242de00d38cd093d9cf"},
	"Eval Notes - NSO":          {"1327528d0836fda8acd0b3ea5c84991862427547af48d1f1ced5a4ef9bd4fe81"},
	"Eval Notes - Referee":      {"7b2e86f4718ff686e42a8eb5efbad0c517b32aeedccd49669e568b9dee42a563"},
	"Expulsion-Suspension Form": {"88eab5c71288c62280fb19148b0c95379e2bd5b1a672c57b9e0927292fecf9b7", "9f816c6be97628b45a09dffa83bb277db19a645083d9dce6978a201c16574b98"},
	"Game Clock":                {"079cdf2fb4eece62c97892f67444f1ca14b37597ae29e26b0e563f4293b4e0e9"},
	"Game Summary":              {"3030563045c8b9106e44076042a702b1e1b0bd74fad3d29e179949ea4608ad7a", "3c9c2c1bf8afb0a3b6b741868f382d42e8dd01e6988a8e90e989fdf1bf8dd855"},
	"IGRF":                      {"053ade0524923d05133a42d642aa8be0b4323e5c8c333c579eca8b64e4b4f43e", "fa708bac3f243951f5d5fe33fe863731b5f658a7a864aba66a1657a727a74db7"},
	"LU":                        {"c692a1274139eb2fe00ffd266893e4961588db509e9abfa5801934867ff901c2"},
	"Lineups":                   {"26bb64e2ae9beec767635d8b4024f75a4c1785aaee0d027a0003f020c6a22355"},
	"OS Offset":                 {"c3f971c515cd8d1e5daa4039f8fd570e25c6e8188c0039cc6a4438595ccc453f"},
	"Official Reviews":          {"0ec277d8c4800c6df7a2695c4b09d8f2bcc9ef1e234ec456c6ad2e74a8e4b0e1"},
	"PT":                        {"c55a8a5718670e5f3e2b4ab63291fa2e4d72d53d3128761554430c8aa2a13b55"},
	"Paperwork Envelope":        {"fcb0b698d2c7f1b9d3f24c87d6662961b12d6c771b3537e490d757e01b997644"},
	"Penalties":                 {"b6befc18078796acf4d0b6bb7dabfcf03c665a91068766e786cca75b648f8ef5"},
	"Penalties-Lineups":         {"a48181e1a4fe360e6f1fe2d5362def6e1cbe785ca91db1d574a3a8e971b845eb"},
	"Penalty Box":               {"88a318d0208fb9c84ecb2146967615b3366b1f1973ef8ec0c20f6c77e632dc67"},
	"Penalty Summary":           {"26d1759e370f11d089fc916c37b61769df16a42ac3e45ba7e92b64cc82f1295c"},
	"Read Me":                   {"93cf8c5d0511e18468ebe8609933195155f940714ac95f0885b593153b092453", "84d101a175f10fb68033cc6586959c90dd4c9606102462fd3b704208b62a1f13"},
	"Rosters":                   {"70cedd04ec21956ff9bb250dd10f3c7fec2d8ca03f36adcddd27a8ca5f58a6b8"},
	"SK":                        {"efebc7932abc975e75706b84ed4283930cbf3fd762dd51adce05e29aa40390e7"},
	"Score":                     {"ae2ca246c5a6332d211b360b02f866cd87d46f61777679ffdeec44299a67873e"},
}
