#!/bin/sh
set -eu
mysql --default-character-set=utf8mb4 --host=mysql --user="$DEMO_USER" "$DEMO_DB" <<'SQL'
UPDATE videos v JOIN users u ON u.id=v.user_id
SET v.published_at=TIMESTAMPADD(MINUTE,-(v.id % 60),UTC_TIMESTAMP(3))
WHERE v.status='ready' AND u.username IN ('demo','orbit','prism')
  AND v.description LIKE '光影实验室 · 第 % 期'
  AND v.title IN ('霓虹旋臂','无限海岸线','暮色日轮','三角形的秘密','蓝色潮汐','分形星云');
SELECT ROW_COUNT() AS refreshed;
SQL
