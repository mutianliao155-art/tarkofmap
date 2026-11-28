# -*- coding: utf-8 -*-
import json
W = r"C:/Users/XOS/Documents/deepseek-harness/default-workspace"
items = json.load(open(W + "/td_items_zh.json", encoding="utf-8"))["data"]
ids = ["5449016a4bdc2d6f028b456f","569668774bdc2da2298b4568","5696686a4bdc2da3298b456a",
"675aaae1dcf102478202c537","675aaae75a3ab8372d0b02a7","675aaa8f7f3c962069072b27",
"675aaa003107dac10006332f","675aab0d6b6addc02a08f097","675aaa9a3107dac100063331",
"675aaaf674a7619a5304c233","675aaab74bca0b001d02f356","67e183377c6c2011970f3149"]
print(json.dumps({i: items.get(i+" Name") for i in ids}, ensure_ascii=True))
