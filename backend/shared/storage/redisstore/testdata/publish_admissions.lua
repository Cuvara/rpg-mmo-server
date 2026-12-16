-- publish_admissions.lua
-- KEYS[1] servers:id:{server_id}; KEYS[2] servers:admitted:{game}:{server_id}
-- ARGV[1] default game id; ARGV[2] this server's game id; ARGV[3] ttl ms;
-- ARGV[4..] admitted user ids (the whole set; player_count = #ARGV - 3).
if redis.call('EXISTS', KEYS[1]) == 0 then
    return 0
end
local current = redis.call('HGET', KEYS[1], 'game_id')
if not current or current == '' then
    current = ARGV[1]
end
if current ~= ARGV[2] then
    return 0
end
redis.call('HSET', KEYS[1], 'player_count', #ARGV - 3)
redis.call('DEL', KEYS[2])
for i = 4, #ARGV do
    redis.call('SADD', KEYS[2], ARGV[i])
end
if #ARGV > 3 then
    redis.call('PEXPIRE', KEYS[2], ARGV[3])
end
return 1
