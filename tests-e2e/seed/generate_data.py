"""Generate sample seed data as CSV files in ``seed/data/``.

Usage (from tests-e2e/):
    python -m seed.generate_data              # 500 rows per feature
    python -m seed.generate_data --count 50   # smaller set for a quick try

Output is deterministic for a given --count/--random-seed, so re-running produces the
same keys (emails, codes) and the seeder can resume instead of creating duplicates.
"""
import argparse
import csv
import random
import unicodedata
from datetime import date, timedelta

from seed.config import DATA_DIR

PASSWORD = "Password123!"
EMAIL_DOMAIN = "mindcare.test"

FAMILY_NAMES = ["Nguyễn", "Trần", "Lê", "Phạm", "Hoàng", "Huỳnh", "Phan", "Vũ", "Võ", "Đặng",
                "Bùi", "Đỗ", "Hồ", "Ngô", "Dương", "Lý"]
MIDDLE_NAMES = ["Văn", "Thị", "Minh", "Thanh", "Ngọc", "Quốc", "Gia", "Hoài", "Đức", "Thu",
                "Kim", "Bảo", "Hữu", "Khánh"]
GIVEN_NAMES = ["An", "Bình", "Châu", "Dũng", "Giang", "Hà", "Hải", "Hạnh", "Hiếu", "Hoa", "Hùng",
               "Huy", "Khoa", "Lan", "Linh", "Long", "Mai", "Nam", "Nga", "Nhung", "Phong", "Phúc",
               "Quân", "Quỳnh", "Sơn", "Tâm", "Thảo", "Trang", "Tuấn", "Uyên", "Vy", "Yến"]

SPECIALTY_AREAS = ["Tâm lý lâm sàng", "Tâm lý trẻ em", "Tâm lý vị thành niên", "Trị liệu hôn nhân",
                   "Trị liệu gia đình", "Rối loạn lo âu", "Trầm cảm", "Rối loạn giấc ngủ",
                   "Quản lý căng thẳng", "Tâm lý học đường", "Tâm lý lao động", "Nghiện hành vi",
                   "Sang chấn tâm lý", "Rối loạn ăn uống", "Tâm lý người cao tuổi", "Phát triển bản thân",
                   "Trị liệu nhận thức hành vi", "Chánh niệm", "Tâm lý thể thao", "Rối loạn cảm xúc"]
SYMPTOMS = ["Mất ngủ", "Lo âu kéo dài", "Trầm cảm", "Căng thẳng", "Hồi hộp", "Mệt mỏi", "Cáu gắt",
            "Khó tập trung", "Ám ảnh", "Hoảng sợ", "Chán ăn", "Cô đơn", "Tự ti", "Mất động lực"]
LOCATIONS = ["Phòng khám MindCare - Tầng 2", "Phòng khám MindCare - Tầng 3", "Cơ sở Quận 1",
             "Cơ sở Quận 7", "Cơ sở Thủ Đức", "Cơ sở Cầu Giấy", "Tư vấn trực tuyến"]

DIMENSION_THEMES = ["Trầm cảm", "Lo âu", "Căng thẳng", "Giấc ngủ", "Lòng tự trọng", "Cảm xúc",
                    "Quan hệ xã hội", "Tập trung", "Năng lượng", "Ăn uống", "Thích nghi", "Động lực"]
TEMPLATE_THEMES = ["Sàng lọc trầm cảm", "Đánh giá lo âu", "Thang đo căng thẳng", "Chất lượng giấc ngủ",
                   "Sức khỏe tinh thần", "Kiệt sức nghề nghiệp", "Lòng tự trọng", "Hạnh phúc chủ quan",
                   "Cảm xúc tuổi teen", "Thích nghi sinh viên"]
OPTION_SCALES = [
    ["Không bao giờ", "Thỉnh thoảng", "Thường xuyên", "Luôn luôn"],
    ["Không ngày nào", "Vài ngày", "Hơn nửa số ngày", "Gần như mỗi ngày"],
    ["Hoàn toàn không đồng ý", "Không đồng ý", "Đồng ý", "Hoàn toàn đồng ý"],
    ["Có", "Không"],
    ["Rất ít", "Ít", "Trung bình", "Nhiều", "Rất nhiều"],
]
QUESTION_STEMS = ["Bạn cảm thấy khó thư giãn", "Bạn cảm thấy buồn bã, chán nản", "Bạn lo lắng quá mức",
                  "Bạn khó đi vào giấc ngủ", "Bạn mất hứng thú với các hoạt động thường ngày",
                  "Bạn dễ cáu gắt với người xung quanh", "Bạn cảm thấy mệt mỏi, thiếu năng lượng",
                  "Bạn khó tập trung vào công việc", "Bạn cảm thấy mình vô dụng",
                  "Bạn cảm thấy tim đập nhanh khi không vận động", "Bạn cảm thấy cô đơn",
                  "Bạn thấy tương lai mờ mịt"]
QUESTION_PERIODS = ["trong 2 tuần qua", "trong tháng vừa rồi", "gần đây", "trong tuần này"]

FORUM_CATEGORIES = ["General Discussion", "Mental Health", "Wellness Tips"]
FORUM_TOPICS = ["Làm sao để ngủ ngon hơn", "Chia sẻ cách vượt qua áp lực thi cử", "Mẹo giảm căng thẳng công việc",
                "Kinh nghiệm thiền mỗi sáng", "Cảm giác lo âu khi đi làm", "Cách nói chuyện với bố mẹ",
                "Vượt qua chia tay", "Thói quen tốt cho sức khỏe tinh thần", "Khi nào nên gặp chuyên gia",
                "Tập thể dục giúp tâm trạng tốt hơn", "Cân bằng học tập và nghỉ ngơi", "Đối phó với burnout"]
FORUM_TAGS = ["giacngu", "camxuc", "stress", "lolau", "thien", "suckhoe", "hoctap", "congviec",
              "giadinh", "tinhyeu", "chanhniem", "tuvan"]
COMMENT_TEXTS = ["Cảm ơn bạn đã chia sẻ, mình cũng từng như vậy.", "Bài viết rất hữu ích!",
                 "Bạn thử tập thở sâu 5 phút mỗi tối xem sao.", "Mình nghĩ bạn nên trao đổi với chuyên gia.",
                 "Đồng cảm với bạn, cố lên nhé!", "Mình đã áp dụng và thấy hiệu quả.",
                 "Có ai có thêm kinh nghiệm không ạ?", "Cảm ơn, mình sẽ thử cách này.",
                 "Viết nhật ký cũng giúp mình rất nhiều.", "Hãy dành thời gian cho bản thân nhiều hơn."]
SHIFTS = ["Ca Sáng (08h-12h)", "Ca Chiều (13h-17h)"]


def ascii_slug(text: str) -> str:
    text = text.replace("đ", "d").replace("Đ", "D")
    text = unicodedata.normalize("NFKD", text).encode("ascii", "ignore").decode()
    return "-".join("".join(c if c.isalnum() else " " for c in text.lower()).split())


def full_name(rng: random.Random) -> str:
    return f"{rng.choice(FAMILY_NAMES)} {rng.choice(MIDDLE_NAMES)} {rng.choice(GIVEN_NAMES)}"


def birth_date(rng: random.Random, min_age: int, max_age: int) -> str:
    days = rng.randint(min_age * 365, max_age * 365)
    return (date(2026, 1, 1) - timedelta(days=days)).isoformat()


def write_csv(name: str, rows: list):
    DATA_DIR.mkdir(parents=True, exist_ok=True)
    path = DATA_DIR / f"{name}.csv"
    with path.open("w", newline="", encoding="utf-8") as fh:
        writer = csv.DictWriter(fh, fieldnames=list(rows[0].keys()))
        writer.writeheader()
        writer.writerows(rows)
    print(f"  {path.relative_to(DATA_DIR.parent.parent)}: {len(rows)} rows")


def gen_accounts(rng, n, role):
    prefix = "patient" if role == "PATIENT" else "expert"
    rows = []
    for i in range(1, n + 1):
        rows.append({
            "email": f"seed.{prefix}{i:04d}@{EMAIL_DOMAIN}",
            "full_name": full_name(rng),
            "date_of_birth": birth_date(rng, 18, 60) if role == "PATIENT" else birth_date(rng, 27, 65),
            "password": PASSWORD,
            "role": role,
        })
    return rows


def gen_expert_profiles(rng, experts, specializations):
    rows = []
    for expert in experts:
        years = rng.randint(2, 25)
        area = rng.choice(SPECIALTY_AREAS)
        days = sorted(rng.sample(range(1, 8), rng.randint(2, 5)))
        rows.append({
            "email": expert["email"],
            "bio": f"Chuyên gia {area.lower()} với {years} năm kinh nghiệm, đồng hành cùng thân chủ "
                   f"vượt qua {rng.choice(SYMPTOMS).lower()} và {rng.choice(SYMPTOMS).lower()}.",
            "intro_video_url": f"https://www.youtube.com/watch?v=seed{rng.randint(10000, 99999)}",
            "specialization": rng.choice(specializations)["name"],
            "schedule_days": " ".join(str(d) for d in days),  # 1=Mon ... 7=Sun
            "shift_name": rng.choice(SHIFTS),
            "price": rng.choice([200000, 300000, 350000, 400000, 500000, 600000]),
            "generate_days": rng.choice([7, 14, 21]),
        })
    return rows


def gen_specializations(rng, n):
    rows = []
    for i in range(1, n + 1):
        area = SPECIALTY_AREAS[(i - 1) % len(SPECIALTY_AREAS)]
        name = f"{area} {i:03d}"
        rows.append({
            "code": f"SEED-SPEC-{i:04d}",
            "name": name,
            "slug": f"seed-{ascii_slug(name)}",
            "description": f"Chuyên khoa {area.lower()} - hỗ trợ đánh giá và trị liệu chuyên sâu.",
            "symptoms": ", ".join(rng.sample(SYMPTOMS, rng.randint(2, 4))),
            "location": rng.choice(LOCATIONS),
        })
    return rows


def gen_dimensions(n):
    rows = []
    for i in range(1, n + 1):
        theme = DIMENSION_THEMES[(i - 1) % len(DIMENSION_THEMES)]
        rows.append({
            "code": f"SEED_DIM_{i:04d}",
            "name": f"{theme} {i:03d}",
            "description": f"Khía cạnh đo lường mức độ {theme.lower()}.",
        })
    return rows


def gen_option_groups(n):
    rows = []
    for i in range(1, n + 1):
        scale = OPTION_SCALES[(i - 1) % len(OPTION_SCALES)]
        rows.append({
            "group_code": f"SEED_OPT_{i:04d}",
            "group_name": f"Thang {len(scale)} mức #{i:03d}",
            "description": " / ".join(scale),
            # label:value:score separated by "|"; order is the position in the list
            "options": "|".join(f"{label}:{idx}:{idx}" for idx, label in enumerate(scale)),
        })
    return rows


def gen_templates(n):
    rows = []
    for i in range(1, n + 1):
        theme = TEMPLATE_THEMES[(i - 1) % len(TEMPLATE_THEMES)]
        rows.append({
            "code": f"SEED_TPL_{i:04d}",
            "title": f"{theme} #{i:03d}",
            "description": f"Bài đánh giá {theme.lower()} dành cho người dùng MindCare.",
        })
    return rows


def gen_questions(rng, n, templates, dimensions, option_groups, per_template=10):
    rows = []
    for i in range(n):
        template = templates[(i // per_template) % len(templates)]
        rows.append({
            "template_code": template["code"],
            "group_code": option_groups[(i // per_template) % len(option_groups)]["group_code"],
            "dimension_code": rng.choice(dimensions[:20])["code"],
            "question_order": i % per_template + 1,
            "content": f"{rng.choice(QUESTION_STEMS)} {rng.choice(QUESTION_PERIODS)}? (#{i + 1:04d})",
        })
    return rows


def gen_forum_posts(rng, n, authors):
    rows = []
    for i in range(1, n + 1):
        topic = rng.choice(FORUM_TOPICS)
        rows.append({
            "post_key": f"SEED-POST-{i:04d}",
            "author_email": rng.choice(authors)["email"],
            "category": rng.choice(FORUM_CATEGORIES),
            "title": f"{topic} [{i:04d}]",
            "summary": f"Thảo luận: {topic.lower()}",
            "content": f"Mình muốn chia sẻ về chủ đề {topic.lower()}. "
                       f"{rng.choice(COMMENT_TEXTS)} Mọi người có góp ý gì không?",
            "tags": " ".join(rng.sample(FORUM_TAGS, rng.randint(1, 3))),
        })
    return rows


def gen_forum_comments(rng, n, posts, authors):
    rows = []
    for i in range(1, n + 1):
        rows.append({
            "comment_key": f"SEED-CMT-{i:04d}",
            "post_key": rng.choice(posts)["post_key"],
            "author_email": rng.choice(authors)["email"],
            "content": f"{rng.choice(COMMENT_TEXTS)} (#{i:04d})",
        })
    return rows


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--count", type=int, default=500, help="rows per feature (default 500)")
    parser.add_argument("--authors", type=int, default=40,
                        help="how many seeded patients/experts write forum posts & comments (default 40 each)")
    parser.add_argument("--random-seed", type=int, default=2026)
    args = parser.parse_args()

    rng = random.Random(args.random_seed)
    n = args.count

    patients = gen_accounts(rng, n, "PATIENT")
    experts = gen_accounts(rng, n, "EXPERT")
    specializations = gen_specializations(rng, n)
    dimensions = gen_dimensions(n)
    option_groups = gen_option_groups(n)
    templates = gen_templates(n)
    questions = gen_questions(rng, n, templates, dimensions, option_groups)
    authors = patients[:args.authors] + experts[:args.authors]
    posts = gen_forum_posts(rng, n, authors)

    print(f"Writing CSV files ({n} rows per feature):")
    write_csv("patients", patients)
    write_csv("experts", experts)
    write_csv("specializations", specializations)
    write_csv("expert_profiles", gen_expert_profiles(rng, experts, specializations[:20]))
    write_csv("assessment_dimensions", dimensions)
    write_csv("assessment_option_groups", option_groups)
    write_csv("assessment_templates", templates)
    write_csv("assessment_questions", questions)
    write_csv("forum_posts", posts)
    write_csv("forum_comments", gen_forum_comments(rng, n, posts, authors))


if __name__ == "__main__":
    main()
