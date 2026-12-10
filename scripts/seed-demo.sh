#!/usr/bin/env bash
# Seeds a demo menu and a handful of orders in different states, for screenshots and demos.
# Usage: scripts/seed-demo.sh [api-url] [merchant-token]
set -euo pipefail

API="${1:-http://localhost:8080}"
TOKEN="${2:-${DEV_MERCHANT_TOKEN:-dev-merchant-token}}"
AUTH="Authorization: Bearer $TOKEN"
JSON='Content-Type: application/json'

field() { python3 -c "import sys,json; print(json.load(sys.stdin)['data']['$1'])"; }

MERCHANT=$(curl -fsS "$API/api/v1/merchant" -H "$AUTH" | field id)
echo "merchant $MERCHANT"

declare -a IDS
add_product() { # sku name price_satang stock
  local id
  id=$(curl -fsS -X POST "$API/api/v1/products" -H "$AUTH" -H "$JSON" \
    -d "{\"sku\":\"$1\",\"name\":\"$2\",\"price_satang\":$3,\"initial_stock\":$4}" | field id)
  IDS+=("$id")
  echo "product $1 -> $id"
}

RUN=$RANDOM
add_product "KAPRAO-$RUN" "Pad Kra Pao Moo Krob" 6500 40
add_product "KHAOMAN-$RUN" "Khao Man Gai" 5500 25
add_product "TOMYUM-$RUN" "Tom Yum Goong" 12000 12
add_product "SOMTAM-$RUN" "Som Tam Thai" 4500 30
add_product "MANGO-$RUN" "Mango Sticky Rice" 8000 3

order() { # customer note items-json -> order id
  curl -fsS -X POST "$API/api/v1/orders" -H "$JSON" -H "Idempotency-Key: seed-$RUN-$RANDOM-$RANDOM" \
    -d "{\"merchant_id\":\"$MERCHANT\",\"customer_name\":\"$1\",\"note\":\"$2\",\"items\":$3}" | field id
}
act() { curl -fsS -X POST "$API/api/v1/orders/$1/$2" -H "$AUTH" >/dev/null; }
item() { echo "{\"product_id\":\"${IDS[$1]}\",\"quantity\":$2}"; }

o1=$(order "สมชาย" "ไม่เผ็ด" "[$(item 0 2),$(item 3 1)]")
o2=$(order "Nok" "" "[$(item 1 1)]")
o3=$(order "ปิยะนุช" "extra rice" "[$(item 2 1),$(item 0 1)]"); act "$o3" accept
o4=$(order "Beam" "" "[$(item 4 2)]"); act "$o4" accept; act "$o4" start-preparation
o5=$(order "Tong" "" "[$(item 1 2),$(item 3 2)]"); act "$o5" accept; act "$o5" start-preparation; act "$o5" mark-ready
o6=$(order "อรุณี" "" "[$(item 0 1)]"); act "$o6" accept; act "$o6" start-preparation; act "$o6" mark-ready; act "$o6" complete
o7=$(order "Mild" "" "[$(item 2 1)]"); act "$o7" reject
echo "orders: new $o1 $o2 · accepted $o3 · cooking $o4 · ready $o5 · completed $o6 · rejected $o7"
