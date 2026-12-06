#!/usr/bin/env python3
"""Fill a running server with believable demo data.

Creates sellers with shops, products, freshness pledges (which the worker then
anchors on chain), ONNX device freshness reports, buyer reviews and vouchers,
so the app has real market-assistant data to show.

Usage:
    python3 scripts/seed_demo.py [--base-url http://localhost:5050]

Freshness AI runs strictly via ONNX on mobile; no server AI or OpenAI key is
used.
"""

import argparse
import json
import random
import subprocess
import sys
import time
import urllib.error
import urllib.request
from datetime import datetime, timedelta, timezone

PASSWORD = "Passw0rd!"


class Api:
    def __init__(self, base_url):
        self.base_url = base_url.rstrip("/")
        self.token = None

    def _call(self, method, path, body=None, token=None):
        url = f"{self.base_url}{path}"
        data = json.dumps(body).encode() if body is not None else None
        request = urllib.request.Request(url, data=data, method=method)
        request.add_header("Content-Type", "application/json")
        bearer = token if token is not None else self.token
        if bearer:
            request.add_header("Authorization", f"Bearer {bearer}")
        # The API rate-limits writes, and seeding is a burst of them. Backing
        # off and retrying is the difference between a full catalogue and one
        # that stops halfway with seven shops done.
        for attempt in range(8):
            try:
                with urllib.request.urlopen(request, timeout=20) as response:
                    raw = response.read().decode()
                    return json.loads(raw) if raw else {}
            except urllib.error.HTTPError as error:
                detail = error.read().decode()[:200]
                if error.code == 429 and attempt < 7:
                    # The server says exactly how long to wait; guessing was
                    # not enough for a burst of 150-odd writes against a
                    # 120-per-minute limit.
                    wait = error.headers.get("Retry-After")
                    time.sleep(int(wait) + 1 if wait and wait.isdigit() else 15)
                    request = urllib.request.Request(url, data=data, method=method)
                    request.add_header("Content-Type", "application/json")
                    if bearer:
                        request.add_header("Authorization", f"Bearer {bearer}")
                    continue
                raise RuntimeError(
                    f"{method} {path} -> {error.code}: {detail}"
                ) from None
            except urllib.error.URLError as error:
                raise RuntimeError(f"cannot reach {url}: {error.reason}") from None
        raise RuntimeError(f"{method} {path}: rate limited after several retries")

    def get(self, path, token=None):
        return self._call("GET", path, token=token)

    def post(self, path, body, token=None):
        return self._call("POST", path, body, token=token)

    def put(self, path, body, token=None):
        return self._call("PUT", path, body, token=token)

    def login(self, email):
        return self.post("/v1/auth/login", {"email": email, "password": PASSWORD})[
            "accessToken"
        ]

    def seller_token(self, owner_user_id):
        """Signs in as a shop's owner so their products can be edited.

        Shops carry an owner id, not an email, and the demo accounts are created
        with a per-run suffix nobody records. The address is read back out of
        the database the stack is already running -- this is a tool for a local
        demo, not something that ships.
        """
        email = owner_email(owner_user_id)
        if email is None:
            return None
        try:
            return self.login(email)
        except RuntimeError:
            return None

    def register(self, email, display_name):
        auth = self.post(
            "/v1/auth/register",
            {"email": email, "password": PASSWORD, "displayName": display_name},
        )
        return auth["accessToken"]

    def become_seller(self, token):
        auth = self.post("/v1/me/become-seller", {}, token=token)
        return auth.get("accessToken") or token


# Real districts of Ho Chi Minh City so the map has something sensible to show.
SHOPS = [
    {
        "name": "Rau Sạch Cô Ba",
        "description": "Rau củ Đà Lạt nhập mới mỗi sáng, có ghi nhận độ tươi từng lô tại sạp.",
        "address": "Chợ Bến Thành, Quận 1, TP.HCM",
        "phone": "0901234001",
        "zalo": "0901234001",
        "openHours": "05:30 - 18:30",
        "latitude": 10.7721,
        "longitude": 106.6980,
        "category": "vegetables",
        "tags": ["Đà Lạt", "nhập mới sáng nay"],
        "products": [
            ("Cải ngọt Đà Lạt", 18000, 9.1, "Thu hoạch sáng nay, lá còn phấn.", "bó"),
            ("Xà lách Romaine", 32000, 8.7, "Bảo quản mát 4°C từ vườn.", "kg"),
            ("Cà chua bi hữu cơ", 45000, 8.9, "Giống cherry, độ ngọt cao.", "hộp 500g"),
            ("Dưa leo baby", 25000, 8.4, "Vỏ mỏng, không hạt.", "kg"),
        ],
        "pledges": 4,
        "reviews": [(5, "Rau tươi, quét mã ra đúng lô luôn."),
                    (5, "Mua 3 lần tại sạp đều tươi và cân đủ."),
                    (4, "Chất lượng tốt, giá nhỉnh hơn mặt bằng một chút.")],
        "voucher": ("RAUSACH10", "Giảm 10% khi mua rau củ tại sạp", 10, True, 100000),
    },
    {
        "name": "Thịt Sạch Minh Anh",
        "description": "Thịt heo, bò nhập từ trang trại đạt chuẩn VietGAP, cắt tại quầy.",
        "address": "234 Nguyễn Trãi, Quận 5, TP.HCM",
        "phone": "0901234002",
        "zalo": "0901234002",
        "openHours": "06:00 - 19:00",
        "latitude": 10.7546,
        "longitude": 106.6634,
        "category": "meat",
        "tags": ["VietGAP", "mổ trong ngày"],
        "products": [
            ("Ba rọi heo rút sườn", 165000, 8.8, "Heo mổ trong ngày, thịt dẻo hồng.", "kg"),
            ("Thăn bò Úc nhập khẩu", 420000, 9.0, "Nhập nguyên khối, cắt theo yêu cầu tại quầy.", "kg"),
            ("Sườn non heo", 189000, 8.5, "Sườn mềm, tỉ lệ nạc mỡ cân đối.", "kg"),
        ],
        "pledges": 3,
        "reviews": [(5, "Thịt tươi, có mã truy xuất rõ ràng."),
                    (4, "Cắt sạch sẽ, cân đủ, sẽ quay lại.")],
        "voucher": ("THIT50K", "Giảm 50.000đ khi mua từ 300k", 50000, False, 300000),
    },
    {
        "name": "Hải Sản Cần Giờ",
        "description": "Hải sản đánh bắt tại Cần Giờ, về sạp mỗi sáng.",
        "address": "12 Duyên Hải, Huyện Cần Giờ, TP.HCM",
        "phone": "0901234003",
        "zalo": "0901234003",
        "openHours": "05:00 - 17:30",
        "latitude": 10.4114,
        "longitude": 106.9548,
        "category": "seafood",
        "tags": ["Cần Giờ", "đánh bắt tự nhiên"],
        "products": [
            ("Tôm sú tươi size 20", 380000, 8.6, "Tôm còn nhảy, bảo quản đá vảy.", "kg"),
            ("Mực lá Cần Giờ", 295000, 8.2, "Mực dày mình, đánh bắt đêm qua.", "kg"),
            ("Cá chẽm nguyên con", 178000, 8.0, "Cá 1.2-1.5kg, làm sạch tại chỗ.", "kg"),
        ],
        "pledges": 2,
        "reviews": [(4, "Tôm chắc thịt, ướp đá tươi tại quầy."),
                    (3, "Mực hơi nhỏ so với hình.")],
        "voucher": None,
    },
    {
        "name": "Trái Cây Nhà Vườn Cái Mơn",
        "description": "Trái cây miền Tây, hái tại vườn và về sạp mỗi sáng.",
        "address": "56 Lê Văn Việt, TP. Thủ Đức, TP.HCM",
        "phone": "0901234004",
        "zalo": "0901234004",
        "openHours": "07:00 - 20:30",
        "latitude": 10.8462,
        "longitude": 106.7803,
        "category": "fruit",
        "tags": ["miền Tây", "chín cây"],
        "products": [
            ("Sầu riêng Ri6", 145000, 9.2, "Cơm vàng hạt lép, chín cây.", "kg"),
            ("Xoài cát Hòa Lộc", 89000, 8.8, "Trái 400-500g, ngọt đậm.", "kg"),
            ("Chôm chôm nhãn", 62000, 8.3, "Hái sáng, cuống còn xanh.", "kg"),
        ],
        "pledges": 3,
        "reviews": [(5, "Sầu riêng ngon đúng chuẩn Ri6.")],
        "voucher": ("TRAICAY15", "Giảm 15% trái cây theo mùa", 15, True, 150000),
    },
    {
        "name": "Nông Sản Hữu Cơ An Nhiên",
        "description": "Cửa hàng mới mở, đang xây dựng dữ liệu truy xuất.",
        "address": "88 Phan Xích Long, Quận Phú Nhuận, TP.HCM",
        "phone": "0901234005",
        "zalo": "0901234005",
        "openHours": "07:00 - 20:00",
        "latitude": 10.7995,
        "longitude": 106.6822,
        "category": "fresh_produce",
        "tags": ["hữu cơ"],
        "products": [
            ("Gạo ST25 túi 5kg", 185000, 8.0, "Gạo vụ mới, đóng túi hút chân không.", "túi 5kg"),
            ("Trứng gà thả vườn", 42000, 8.1, "Hộp 10 quả, gà nuôi thả.", "hộp 10 quả"),
        ],
        # Deliberately none: gives the app a shop with no trust data, which is a
        # different state from a shop that scored badly.
        "pledges": 0,
        "reviews": [],
        "voucher": None,
    },
    # The set below spreads across the city so that anywhere in central Ho Chi
    # Minh City has something inside the 5 km ring. A demo run from one office
    # should not depend on standing next to one particular market.
    {
        "name": "Rau Củ Sạch Bình Thạnh",
        "description": "Rau củ theo mùa, nhập từ hợp tác xã Củ Chi mỗi sáng.",
        "address": "215 Điện Biên Phủ, Quận Bình Thạnh, TP.HCM",
        "phone": "0901234006",
        "zalo": "0901234006",
        "openHours": "05:30 - 18:00",
        "latitude": 10.8010,
        "longitude": 106.7110,
        "category": "vegetables",
        "tags": ["Củ Chi", "theo mùa"],
        "products": [
            ("Rau muống nước", 12000, 8.6, "Cọng nhỏ, hái sáng cùng ngày.", "bó"),
            ("Bí đao xanh", 21000, 8.4, "Trái non, vỏ còn phấn.", "kg"),
            ("Mồng tơi", 11000, 8.5, "Lá dày, không dập.", "bó"),
            ("Khổ qua rừng", 38000, 8.2, "Trái nhỏ, vị đắng thanh.", "kg"),
        ],
        "pledges": 3,
        "reviews": [(5, "Rau tươi, giá mềm hơn siêu thị."),
                    (4, "Sạp gọn gàng, giá niêm yết rõ ràng.")],
        "voucher": ("RAUBT12", "Giảm 12% khi mua rau củ", 12, True, 80000),
    },
    {
        "name": "Thủy Hải Sản Tân Bình",
        "description": "Hải sản tươi sống và cấp đông nhanh, có tem truy xuất từng lô.",
        "address": "42 Cộng Hòa, Quận Tân Bình, TP.HCM",
        "phone": "0901234007",
        "zalo": "0901234007",
        "openHours": "06:00 - 19:30",
        "latitude": 10.8015,
        "longitude": 106.6520,
        "category": "seafood",
        "tags": ["cấp đông nhanh", "có tem lô"],
        "products": [
            ("Cá hồi Na Uy phi lê", 520000, 8.9, "Nhập nguyên con, cắt theo yêu cầu.", "kg"),
            ("Bạch tuộc baby", 245000, 8.3, "Làm sạch, cấp đông -40°C.", "kg"),
            ("Nghêu Bến Tre", 48000, 8.1, "Ngâm nhả cát 6 tiếng.", "kg"),
        ],
        "pledges": 2,
        "reviews": [(5, "Cá hồi tươi, quét mã ra đúng ngày nhập."),
                    (4, "Nghêu sạch cát, nấu ngọt nước.")],
        "voucher": None,
    },
    {
        "name": "Trái Cây Nhập Khẩu Quận 7",
        "description": "Trái cây nhập khẩu, bảo quản lạnh từ kho tới quầy.",
        "address": "1058 Nguyễn Văn Linh, Quận 7, TP.HCM",
        "phone": "0901234008",
        "zalo": "0901234008",
        "openHours": "07:30 - 21:00",
        "latitude": 10.7290,
        "longitude": 106.7180,
        "category": "fruit",
        "tags": ["nhập khẩu", "bảo quản lạnh"],
        "products": [
            ("Táo Envy New Zealand", 165000, 9.0, "Size 70-80, giòn ngọt.", "kg"),
            ("Nho mẫu đơn Hàn Quốc", 480000, 8.8, "Hộp 1kg, còn nguyên phấn.", "hộp 1kg"),
            ("Kiwi vàng Zespri", 128000, 8.5, "Chín tới, ăn được ngay.", "hộp 500g"),
            ("Cam vàng Úc", 89000, 8.4, "Nhiều nước, ít hạt.", "kg"),
        ],
        "pledges": 3,
        "reviews": [(5, "Nho ngon, đóng hộp cẩn thận."),
                    (5, "Táo giòn đúng như mô tả."),
                    (4, "Giá cao nhưng chất lượng ổn định.")],
        "voucher": ("NHAPKHAU20", "Giảm 20.000đ khi mua từ 200k", 20000, False, 200000),
    },
    {
        "name": "Thịt Tươi Gò Vấp",
        "description": "Thịt heo và gà ta, giết mổ tập trung có kiểm dịch.",
        "address": "88 Quang Trung, Quận Gò Vấp, TP.HCM",
        "phone": "0901234009",
        "zalo": "0901234009",
        "openHours": "05:30 - 18:30",
        "latitude": 10.8380,
        "longitude": 106.6650,
        "category": "meat",
        "tags": ["có kiểm dịch", "mổ trong ngày"],
        "products": [
            ("Gà ta nguyên con", 145000, 8.7, "Gà thả vườn, 1.5-1.8kg.", "kg"),
            ("Nạc dăm heo", 138000, 8.5, "Thớ mềm, ít mỡ.", "kg"),
            ("Xương ống heo", 62000, 8.0, "Ninh nước dùng ngọt.", "kg"),
        ],
        "pledges": 2,
        "reviews": [(4, "Gà chắc thịt, luộc lên thơm.")],
        "voucher": None,
    },
    {
        "name": "Nông Sản Thủ Đức",
        "description": "Nông sản Lâm Đồng về thẳng kho Thủ Đức mỗi đêm.",
        "address": "12 Võ Văn Ngân, TP. Thủ Đức, TP.HCM",
        "phone": "0901234010",
        "zalo": "0901234010",
        "openHours": "05:30 - 19:00",
        "latitude": 10.8500,
        "longitude": 106.7570,
        "category": "fresh_produce",
        "tags": ["Lâm Đồng", "về đêm"],
        "products": [
            ("Khoai tây Đà Lạt", 32000, 8.6, "Củ đều, vỏ mỏng.", "kg"),
            ("Cà rốt Đà Lạt", 28000, 8.5, "Ngọt, không xơ.", "kg"),
            ("Hành tây tím", 35000, 8.3, "Vỏ khô, không mọc mầm.", "kg"),
            ("Súp lơ xanh", 45000, 8.7, "Bông chặt, cuống non.", "kg"),
        ],
        "pledges": 4,
        "reviews": [(5, "Khoai tây bở, nấu canh ngon."),
                    (4, "Rau về đêm nên sáng mua rất tươi.")],
        "voucher": ("THUDUC10", "Giảm 10% nông sản Đà Lạt", 10, True, 100000),
    },
    {
        "name": "Chợ Quê Quận 10",
        "description": "Đặc sản vùng miền: gạo, trứng, đồ khô có nguồn gốc rõ.",
        "address": "301 Sư Vạn Hạnh, Quận 10, TP.HCM",
        "phone": "0901234011",
        "zalo": "0901234011",
        "openHours": "06:30 - 19:30",
        "latitude": 10.7720,
        "longitude": 106.6680,
        "category": "fresh_produce",
        "tags": ["đặc sản vùng miền"],
        "products": [
            ("Gạo tám Điện Biên", 210000, 8.4, "Túi 5kg, vụ mới.", "túi 5kg"),
            ("Trứng vịt Đồng Tháp", 48000, 8.2, "Hộp 10 quả, vịt chạy đồng.", "hộp 10 quả"),
            ("Nấm hương khô Sa Pa", 155000, 8.6, "Cánh dày, thơm đậm.", "gói 200g"),
        ],
        "pledges": 2,
        "reviews": [(4, "Gạo dẻo, nấu lên thơm."),
                    (5, "Nấm hương thơm, không bị mốc.")],
        "voucher": None,
    },
    {
        "name": "Rau Hữu Cơ Quận 3",
        "description": "Rau hữu cơ trồng nhà kính, có chứng nhận từng luống.",
        "address": "175 Võ Văn Tần, Quận 3, TP.HCM",
        "phone": "0901234012",
        "zalo": "0901234012",
        "openHours": "06:30 - 19:30",
        "latitude": 10.7780,
        "longitude": 106.6870,
        "category": "vegetables",
        "tags": ["hữu cơ", "nhà kính"],
        "products": [
            ("Cải kale xoăn", 68000, 9.0, "Lá non, trồng nhà kính.", "gói 300g"),
            ("Rau chân vịt", 55000, 8.8, "Cắt gốc, rửa sẵn.", "gói 300g"),
            ("Cà chua beef", 72000, 8.7, "Trái to, thịt dày.", "kg"),
        ],
        "pledges": 3,
        "reviews": [(5, "Rau sạch thật, ăn sống được."),
                    (5, "Có chứng nhận rõ ràng, yên tâm."),
                    (4, "Giá cao nhưng xứng đáng.")],
        "voucher": ("HUUCO15", "Giảm 15% rau hữu cơ", 15, True, 120000),
    },
]


def log(message):
    print(message, flush=True)


def owner_email(user_id):
    """Reads a demo account's address straight from the running MongoDB."""
    query = (
        'db = db.getSiblingDB("vngrocery");'
        f'const u = db.auth_users.findOne({{userId: "{user_id}"}});'
        "print(u ? u.emailLower : '');"
    )
    try:
        found = subprocess.run(
            ["docker", "exec", "vngrocery-mongo", "mongosh", "--quiet", "--eval", query],
            capture_output=True,
            text=True,
            timeout=30,
        )
    except (OSError, subprocess.SubprocessError):
        return None

    email = found.stdout.strip()
    return email or None


# Reasons a seller actually gives when a price moves, paired with the direction
# the price takes. A history of bare numbers says nothing; the note is what
# makes the change legible on the product page.
PRICE_MOVES = [
    (0.06, "Nguồn cung giảm do mưa kéo dài."),
    (-0.05, "Vào vụ, hàng về nhiều nên hạ giá."),
    (0.04, "Chi phí vận chuyển tăng."),
    (-0.03, "Điều chỉnh theo giá chợ đầu mối."),
    (0.05, "Hàng tuyển loại 1, giá nhập cao hơn."),
    (-0.04, "Khuyến mãi cuối tuần."),
]


# Staples several shops genuinely stock. Cross-shop price comparison only means
# anything when more than one shop sells the same thing, and every seeded
# product until now was unique to its shop, so the comparison had nothing to
# compare. The name is identical on purpose -- that is what makes two rows the
# same product -- while the price differs, which is the whole point.
SHARED_PRODUCTS = [
    ("Cà chua bi hữu cơ", "vegetables", 45000, "Trái nhỏ, vị ngọt.", "hộp 500g"),
    ("Trứng gà thả vườn", "fresh_produce", 42000, "Hộp 10 quả.", "hộp 10 quả"),
    ("Rau muống nước", "vegetables", 12000, "Cọng nhỏ, hái trong ngày.", "bó"),
    ("Chuối già hương", "fruit", 28000, "Nải 1.2-1.5kg.", "nải"),
]


def seed_shared_products(api, per_product):
    """Put the same staples on several shops, at their own prices.

    Sellers set their own prices, so the spread is what a shopper is meant to
    see. The variation here is deliberate but small -- a market, not a lottery.
    """
    shops = api.get("/v1/shops?pageSize=100")["items"]
    usable = []
    for shop in shops:
        token = api.seller_token(shop["ownerUserId"])
        if token is not None:
            usable.append((shop, token))

    if len(usable) < 2:
        log("Cần ít nhất 2 cửa hàng mở được tài khoản người bán")
        return 0

    added = 0
    for name, category, base, note, unit in SHARED_PRODUCTS:
        chosen = usable[: max(2, min(per_product, len(usable)))]
        for index, (shop, token) in enumerate(chosen):
            existing = api.get(f"/v1/shops/{shop['shopId']}/products")
            items = existing["items"] if isinstance(existing, dict) else existing
            if any(p["name"] == name for p in items):
                continue

            # Spread around the base price so the comparison shows something.
            price = round(base * (0.88 + 0.08 * index) / 1000) * 1000
            api.post(
                f"/v1/shops/{shop['shopId']}/products",
                {
                    "name": name,
                    "description": note,
                    "category": category,
                    "unit": unit,
                    "tags": shop.get("tags", []) or ["phổ thông"],
                    "freshnessNote": note,
                    "freshnessScore": round(8.0 + 0.1 * index, 1),
                    "price": price,
                    "currency": "VND",
                    "status": "published",
                },
                token=token,
            )
            added += 1
        log(f"  {name}: {len(chosen)} cửa hàng")

    log(f"\n{added} sản phẩm dùng chung đã thêm")
    return added


def seed_price_history(api, changes_per_product):
    """Give every published product a real run of price changes.

    A product page shows its change history and a price chart; both are built
    from the audit log, so a product nobody has ever edited has one entry and a
    flat line. This walks the catalogue and makes real edits through the API,
    so the entries are signed and chained exactly like any other change.
    """
    shops = api.get("/v1/shops?pageSize=100")["items"]
    log(f"{len(shops)} cửa hàng")

    touched = 0
    for shop in shops:
        token = api.seller_token(shop["ownerUserId"])
        if token is None:
            log(f"  bỏ qua {shop['name']}: không mở được tài khoản người bán")
            continue

        listing = api.get(f"/v1/shops/{shop['shopId']}/products")
        products = listing["items"] if isinstance(listing, dict) else listing

        for product in products:
            moves = PRICE_MOVES[:changes_per_product]
            current = product
            for index, (delta, note) in enumerate(moves):
                # Rounded to the nearest 1.000d: a real price tag is not
                # 68.317d.
                price = max(1000, round(current["price"] * (1 + delta) / 1000) * 1000)
                current = api.put(
                    f"/v1/shops/{shop['shopId']}/products/{current['productId']}",
                    {
                        "expectedVersion": current["version"],
                        "name": current["name"],
                        "description": current["description"],
                        "category": current["category"],
                        "unit": current.get("unit") or "kg",
                        "tags": current["tags"],
                        "freshnessNote": note,
                        "freshnessScore": current["freshnessScore"],
                        "price": price,
                        "currency": current["currency"],
                        "status": current["status"],
                        "changeReason": note,
                    },
                    token=token,
                )
            touched += 1
        log(f"  {shop['name']}: {len(products)} sản phẩm")

    log(f"\n{touched} sản phẩm, mỗi sản phẩm {changes_per_product} lần đổi giá")
    return touched


def seed(api, suffix, only=None):
    created_shops = []
    wanted = [shop for shop in SHOPS if only is None or shop["name"] in only]

    for index, shop in enumerate(wanted, start=1):
        email = f"seller{index}.{suffix}@vngrocery.demo"
        token = api.register(email, shop["name"])
        token = api.become_seller(token)
        log(f"\n[{index}/{len(wanted)}] {shop['name']}")

        created = api.post(
            "/v1/shops",
            {
                "name": shop["name"],
                "description": shop["description"],
                "address": shop["address"],
                "phone": shop.get("phone", ""),
                "zalo": shop.get("zalo", ""),
                "openHours": shop.get("openHours", ""),
                "latitude": shop["latitude"],
                "longitude": shop["longitude"],
            },
            token=token,
        )
        shop_id = created["shopId"]
        log(f"    shop {shop_id}")

        product_ids = []
        for name, price, score, note, unit in shop["products"]:
            product = api.post(
                f"/v1/shops/{shop_id}/products",
                {
                    "name": name,
                    "description": note,
                    "category": shop["category"],
                    "unit": unit,
                    "tags": shop["tags"],
                    "freshnessNote": note,
                    "freshnessScore": score,
                    "price": price,
                    "currency": "VND",
                    "status": "published",
                },
                token=token,
            )
            product_ids.append((product["productId"], score))
        log(f"    {len(product_ids)} sản phẩm")

        for product_id, score in product_ids[: shop["pledges"]]:
            api.post(
                "/v1/seller/commit",
                {
                    "shopId": shop_id,
                    "productId": product_id,
                    # Slightly below the listed score: a pledge is what the
                    # seller measured, not the ideal figure on the listing.
                    "score": round(score - random.uniform(0, 0.4), 1),
                    "category": shop["category"],
                    "confidence": round(random.uniform(0.86, 0.97), 2),
                    "imageHash": f"seed-{suffix}-{product_id[:8]}",
                    "note": "Cam kết hàng nhập tươi trong ngày, kiểm tra trực tiếp tại sạp.",
                },
                token=token,
            )
        if shop["pledges"]:
            log(f"    {shop['pledges']} cam kết (đang neo lên blockchain)")

        voucher = shop["voucher"]
        if voucher:
            code, title, value, is_percent, min_spend = voucher
            expires = datetime.now(timezone.utc) + timedelta(days=45)
            api.post(
                f"/v1/shops/{shop_id}/vouchers",
                {
                    "code": code,
                    "title": title,
                    "discountValue": value,
                    "isPercent": is_percent,
                    "minSpend": min_spend,
                    "expiresAt": expires.isoformat().replace("+00:00", "Z"),
                    "note": "Áp dụng khi mua trực tiếp tại sạp.",
                },
                token=token,
            )
            log(f"    voucher {code}")

        created_shops.append((shop_id, shop, product_ids))

    # Reviews come from buyers, and a shop only accepts one per account, so each
    # review needs its own reviewer.
    review_count = 0
    report_count = 0
    reviewer_index = 0
    for shop_id, shop, product_ids in created_shops:
        for rev_i, (rating, comment) in enumerate(shop["reviews"]):
            reviewer_index += 1
            token = api.register(
                f"buyer{reviewer_index}.{suffix}@vngrocery.demo",
                f"Khách hàng {reviewer_index}",
            )
            api.post(
                f"/v1/shops/{shop_id}/reviews",
                {"rating": rating, "comment": comment},
                token=token,
            )
            review_count += 1
            if rev_i == 0 and product_ids and report_count < 4:
                pid, pscore = product_ids[0]
                api.post(
                    f"/v1/shops/{shop_id}/products/{pid}/freshness-reports",
                    {
                        "score": round(max(6.5, pscore - 0.2), 1),
                        "category": shop["category"],
                        "confidence": 0.92,
                        "scoreSource": "device",
                        "comment": "Chụp kiểm tra trực tiếp tại quầy bằng AI ONNX trên điện thoại.",
                        "imageHash": f"seed-report-{suffix}-{pid[:8]}",
                    },
                    token=token,
                )
                report_count += 1
    log(f"\n{review_count} đánh giá và {report_count} báo cáo độ tươi ONNX từ {reviewer_index} tài khoản người mua")

    return [(shop_id, shop) for shop_id, shop, _ in created_shops]


def report(api, shops):
    log("\nChờ worker neo hash lên blockchain...")
    time.sleep(18)

    log("\nKết quả:")
    for shop_id, shop in shops:
        detail = api.get(f"/v1/shops/{shop_id}")
        trust = detail.get("trustSummary") or {}
        rating = detail.get("ratingSummary") or {}
        score = trust.get("score", 0)
        grade = trust.get("grade", "-")
        pledges = trust.get("pledgeCount", 0)
        stars = rating.get("averageRating", 0)
        reviews = rating.get("ratingCount", 0)
        log(
            f"  {shop['name']:<32} tin cậy {score:>5.1f} ({grade:<9}) "
            f"· {pledges} cam kết · {stars:.1f}★ / {reviews} đánh giá"
        )


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--base-url", default="http://localhost:5050")
    parser.add_argument(
        "--only",
        help=(
            "Comma-separated shop names to seed. Without it every shop is "
            "seeded, which duplicates any already on the server -- use this to "
            "top up an existing demo database instead of doubling it."
        ),
    )
    parser.add_argument(
        "--list",
        action="store_true",
        help="Print the shop names this script can seed, then exit.",
    )
    parser.add_argument(
        "--shared-products",
        type=int,
        metavar="N",
        help=(
            "Skip seeding shops; instead put a handful of common staples on N "
            "shops each, so the cross-shop price comparison has something to "
            "compare."
        ),
    )
    parser.add_argument(
        "--price-history",
        type=int,
        metavar="N",
        help=(
            "Skip seeding shops; instead apply N real price changes to every "
            "product already on the server, so each one has a change history "
            "and a price chart to show."
        ),
    )
    args = parser.parse_args()

    if args.list:
        for shop in SHOPS:
            log(shop["name"])
        return 0

    only = None
    if args.only:
        only = {name.strip() for name in args.only.split(",") if name.strip()}
        unknown = only - {shop["name"] for shop in SHOPS}
        if unknown:
            print(f"Không có cửa hàng: {', '.join(sorted(unknown))}", file=sys.stderr)
            return 1

    api = Api(args.base_url)
    try:
        api.get("/health")
    except RuntimeError as error:
        print(f"Server không phản hồi: {error}", file=sys.stderr)
        return 1

    if args.shared_products is not None:
        if args.shared_products < 2:
            print("--shared-products phải từ 2 trở lên", file=sys.stderr)
            return 1
        log(f"Thêm mặt hàng phổ thông cho {args.shared_products} cửa hàng mỗi loại")
        seed_shared_products(api, args.shared_products)
        return 0

    if args.price_history is not None:
        if args.price_history < 1 or args.price_history > len(PRICE_MOVES):
            print(
                f"--price-history phải từ 1 đến {len(PRICE_MOVES)}",
                file=sys.stderr,
            )
            return 1
        log(f"Tạo lịch sử giá ({args.price_history} lần đổi mỗi sản phẩm)")
        seed_price_history(api, args.price_history)
        return 0

    suffix = str(int(time.time()))[-6:]
    log(f"Seeding {args.base_url} (hậu tố tài khoản: {suffix})")

    try:
        shops = seed(api, suffix, only)
        report(api, shops)
    except RuntimeError as error:
        print(f"\nSeed thất bại: {error}", file=sys.stderr)
        return 1

    log("\nXong. Đăng nhập bằng bất kỳ tài khoản nào ở trên, mật khẩu: " + PASSWORD)
    return 0


if __name__ == "__main__":
    sys.exit(main())
