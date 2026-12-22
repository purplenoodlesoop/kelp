{-# LANGUAGE BangPatterns #-}
{-# LANGUAGE DeriveAnyClass #-}
{-# LANGUAGE DeriveGeneric #-}
{-# LANGUAGE ExistentialQuantification #-}
{-# LANGUAGE NumericUnderscores #-}
{-# LANGUAGE OverloadedStrings #-}

-- | The benchmark programs of internal/emit/testdata/bench as a Haskell
-- programmer writes them, on the same inputs as the Go forms of this module.
-- It prints lines like those of Go's benchmarks, one for each program whose name
-- contains an argument, or for all:
--
-- > nix run .#bench
module Main (main) where

import Control.DeepSeq (NFData, force)
import Control.Exception (evaluate)
import Control.Monad (forM_, unless, when)
import Control.Monad.State.Strict (State, evalState, modify')
import Data.Aeson (FromJSON, ToJSON, (.:), (.:?), (.=))
import qualified Data.Aeson as Aeson
import Data.Bits (shiftR)
import qualified Data.ByteString.Char8 as B
import qualified Data.ByteString.Lazy as BL
import qualified Data.HashMap.Strict as HM
import Data.IORef (newIORef, readIORef)
import Data.List (isInfixOf)
import qualified Data.Map.Strict as M
import Data.Maybe (mapMaybe)
import Data.Text (Text)
import qualified Data.Text as T
import qualified Data.Vector as V
import qualified Data.Vector.Algorithms.Merge as Merge
import qualified Data.Vector.Unboxed as U
import Data.Word (Word32)
import GHC.Clock (getMonotonicTimeNSec)
import GHC.Generics (Generic)
import System.Environment (getArgs)
import System.Exit (exitFailure)
import System.Mem (performGC)
import Text.Printf (printf)

main :: IO ()
main = do
  names <- getArgs
  forM_ benchmarks $ \(Benchmark label input run) ->
    when (null names || any (`isInfixOf` label) names) $ do
      ref <- evaluate (force input) >>= newIORef
      performGC
      let once = readIORef ref >>= evaluate . force . run
          times :: Int -> IO ()
          times 0 = pure ()
          times n = once >> times (n - 1)
          -- As many runs as take a tenth of a second.
          measure n = do
            start <- getMonotonicTimeNSec
            times n
            end <- getMonotonicTimeNSec
            let took = end - start
            if took >= 100_000_000
              then printf "Benchmark%s/haskell %d %.1f ns/op 0 B/op 0 allocs/op\n" label n (fromIntegral took / fromIntegral n :: Double)
              else measure (max (n + 1) (min (n * 100) (n * 120_000_000 `div` (fromIntegral took + 1))))
      measure 1
  unless agrees $ putStrLn "a result differs from the one of Go" >> exitFailure

data Benchmark = forall a b. (NFData a, NFData b) => Benchmark String a (a -> b)

benchmarks :: [Benchmark]
benchmarks =
  [ Benchmark "List" 1_000_000 listBench
  , Benchmark "Pipeline" (inputs 10_000 1000, V.generate 1000 id) (uncurry total)
  , Benchmark "RecordsPipeline" (items 10_000) recordsPipeline
  , Benchmark "RecordsSimulate" 10_000 (\n -> simulate (items n) 10)
  , Benchmark "Tree" (keys 100_000 1, keys 50_000 1 ++ keys 50_000 2) (uncurry workload)
  , Benchmark "PolySumInt" (U.generate 10_000 id) sumAll
  , Benchmark "PolyMapArray" (U.generate 10_000 id) (U.map (+ 1))
  , Benchmark "Effects/depth1" 10_000_000 ticks
  , Benchmark "Try" 100_000 tryAll
  , Benchmark "Service" (serviceInput 1000) (uncurry respond)
  , Benchmark "Arrays/sort" shuffled (U.modify Merge.sort)
  , Benchmark "MapBuild/1000" (mapKeys 1000) build
  , Benchmark "MapBuild/100000" (mapKeys 100_000) build
  , Benchmark "MapLookUp/1000" (build (mapKeys 1000), mapKeys 1000) (uncurry lookUp)
  , Benchmark "MapLookUp/100000" (build (mapKeys 100_000), mapKeys 100_000) (uncurry lookUp)
  , Benchmark "MapCount" [T.pack ("word" ++ show (i * 7919 `mod` 5000)) | i <- [0 .. 99_999 :: Int]] count
  , Benchmark "SortedMap/grow" (mapKeys 100_000) sortedBuildAndLookUp
  , Benchmark "Json/decode" (BL.toStrict (Aeson.encode users)) decode
  , Benchmark "Json/encode" users (BL.toStrict . Aeson.encode)
  ]

-- | The results that the Go forms give.
agrees :: Bool
agrees =
  listBench 1000 == 500_500
    && respond "{\"user\":\"u1\",\"qty\":3}\n{\"user\":\"x\",\"qty\":1}" (HM.fromList [("u1", 2)]) == "u1:6"
    && tryAll 100 == 4413
    && ticks 10 == 10
    && decode (BL.toStrict (Aeson.encode users)) == users

-- A list, built and folded.

listBench :: Int -> Int
listBench n = go (build' n []) 0
  where
    build' 0 acc = acc
    build' k acc = build' (k - 1) (k : acc)
    go [] !acc = acc
    go (x : xs) !acc = go xs (acc + x)
{-# NOINLINE listBench #-}

-- Parsing with failures, and a table.

total :: [B.ByteString] -> V.Vector Int -> Int
total ss table = sum (mapMaybe (\s -> parse s >>= (table V.!?)) ss)

parse :: B.ByteString -> Maybe Int
parse s = case B.readInt s of
  Just (n, rest) | B.null rest -> Just n
  _ -> Nothing

inputs :: Int -> Int -> [B.ByteString]
inputs n size = zipWith text [0 ..] (take n (drop 1 (iterate next 12345)))
  where
    text :: Int -> Word32 -> B.ByteString
    text i x =
      let ident = B.pack (show (fromIntegral (x `shiftR` 8) `mod` (2 * size)))
       in if i `mod` 10 == 9 then "x" <> ident else ident

next :: Word32 -> Word32
next x = x * 1_664_525 + 1_013_904_223

-- Records.

data Item = Item {active :: !Bool, ident :: !Int, price :: !Double, qty :: !Double}
  deriving (Generic, NFData)

items :: Int -> V.Vector Item
items n = V.generate n $ \i ->
  Item {active = i `mod` 3 /= 0, ident = i, price = fromIntegral (i `mod` 17) + 0.5, qty = fromIntegral (i `mod` 5)}

recordsPipeline :: V.Vector Item -> Double
recordsPipeline = V.foldl' (\acc i -> acc + qty i * price i) 0 . V.filter active . V.map more

more :: Item -> Item
more i = i {qty = qty i + 1}

simulate :: V.Vector Item -> Int -> V.Vector Item
simulate xs 0 = xs
simulate xs k = simulate (V.map more xs) (k - 1)

-- A persistent search tree.

data Tree = Leaf | Node !Tree !Int !Tree

insert :: Int -> Tree -> Tree
insert k Leaf = Node Leaf k Leaf
insert k t@(Node l x r) = case compare k x of
  LT -> Node (insert k l) x r
  GT -> Node l x (insert k r)
  EQ -> t

member :: Int -> Tree -> Bool
member _ Leaf = False
member k (Node l x r) = case compare k x of
  LT -> member k l
  GT -> member k r
  EQ -> True

workload :: [Int] -> [Int] -> Int
workload ins look = length (filter (`member` tree) look)
  where
    tree = foldl' (flip insert) Leaf ins

keys :: Int -> Word32 -> [Int]
keys n seed = map (\x -> fromIntegral (x `shiftR` 12)) (take n (drop 1 (iterate next seed)))

-- Classes.

sumAll :: (Num a, U.Unbox a) => U.Vector a -> a
sumAll = U.foldl' (+) 0

-- An effect, as a monad, and failing.

ticks :: Int -> Int
ticks n = evalState (go n 0) 0
  where
    go :: Int -> Int -> State Int Int
    go 0 !acc = pure acc
    go k !acc = tick >>= \t -> go (k - 1) (acc + t)
    tick = 1 <$ modify' (+ 1)

tryAll :: Int -> Int
tryAll n = go 0 0
  where
    go i !acc
      | i == n = acc
      | otherwise = go (i + 1) (either (const acc) (acc +) (deep i))
    deep i = (+ 1) <$> check i
    check :: Int -> Either Int Int
    check i = if i `mod` 8 == 0 then Left i else Right i

-- A service: decode lines, look up, respond.

respond :: B.ByteString -> HM.HashMap B.ByteString Int -> B.ByteString
respond body prices = B.intercalate "\n" (mapMaybe line (B.lines body))
  where
    line l = do
      (user, rest) <- field "\"user\":\"" '"' l
      (amount, _) <- field "\"qty\":" '}' rest
      n <- parse amount
      p <- HM.lookup user prices
      pure (user <> ":" <> B.pack (show (n * p)))
    -- What stands between the key and the end, and what comes after.
    field key end l =
      let after = B.drop (B.length key) (snd (B.breakSubstring key l))
       in if B.null after then Nothing else Just (B.break (== end) after)

serviceInput :: Int -> (B.ByteString, HM.HashMap B.ByteString Int)
serviceInput n = (B.intercalate "\n" (map line [0 .. n - 1]), HM.fromList [("u" <> int i, i + 1) | i <- [0 .. 99]])
  where
    int = B.pack . show
    line i =
      let user = if i `mod` 10 == 7 then "x" <> int i else "u" <> int (i `mod` 100)
          amount = if i `mod` 50 == 3 then "?" else int (i `mod` 9)
       in "{\"user\":\"" <> user <> "\",\"qty\":" <> amount <> "}"

-- Maps.

shuffled :: U.Vector Int
shuffled = U.generate 10_000 (\i -> i * 7919 `mod` 10_000)

mapKeys :: Int -> [Int]
mapKeys n = [i * 7919 `mod` 1_000_003 | i <- [0 .. n - 1]]

build :: [Int] -> HM.HashMap Int Int
build = foldl' (\m k -> HM.insert k k m) HM.empty

lookUp :: HM.HashMap Int Int -> [Int] -> Int
lookUp m = foldl' (\s k -> s + HM.findWithDefault 0 k m) 0

count :: [Text] -> HM.HashMap Text Int
count = foldl' (\m w -> HM.insertWith (+) w 1 m) HM.empty

sortedBuildAndLookUp :: [Int] -> Int
sortedBuildAndLookUp ks = foldl' (\s k -> s + M.findWithDefault 0 k m) 0 ks
  where
    m = foldl' (\acc k -> M.insert k k acc) M.empty ks

-- JSON.

data Bought = Bought {boughtName :: !Text, boughtQuantity :: !Int, boughtPrice :: !Double}
  deriving (Eq, Generic, NFData)

instance FromJSON Bought where
  parseJSON = Aeson.withObject "Item" $ \o -> Bought <$> o .: "name" <*> o .: "quantity" <*> o .: "price"

instance ToJSON Bought where
  toJSON b = Aeson.object ["name" .= boughtName b, "quantity" .= boughtQuantity b, "price" .= boughtPrice b]
  toEncoding b = Aeson.pairs ("name" .= boughtName b <> "quantity" .= boughtQuantity b <> "price" .= boughtPrice b)

data User = User {userId :: !Text, userName :: !Text, userEmail :: !(Maybe Text), userItems :: ![Bought]}
  deriving (Eq, Generic, NFData)

instance FromJSON User where
  parseJSON = Aeson.withObject "User" $ \o ->
    User <$> o .: "id" <*> o .: "name" <*> o .:? "email" <*> o .: "items"

instance ToJSON User where
  toJSON u = Aeson.object ["id" .= userId u, "name" .= userName u, "email" .= userEmail u, "items" .= userItems u]
  toEncoding u = Aeson.pairs ("id" .= userId u <> "name" .= userName u <> "email" .= userEmail u <> "items" .= userItems u)

users :: [User]
users =
  [ User
      { userId = T.pack (show i)
      , userName = "Some \"Name\""
      , userEmail = if even i then Just (T.pack ("user" ++ show i ++ "@example.org")) else Nothing
      , userItems = [Bought "apple" 3 1.25, Bought "pear" 1 0.5]
      }
  | i <- [0 .. 999 :: Int]
  ]

decode :: B.ByteString -> [User]
decode = either error id . Aeson.eitherDecodeStrict
